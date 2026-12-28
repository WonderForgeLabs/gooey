package serve

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// Surface is what a host stores for one served surface: its markup, the
// values the markup binds and the revision of its state. Version changes
// when the markup changes, Revision when the state changes.
//
// Values are plain Go values, keyed by the binding's root name: string,
// int, int64, bool, float64, and []map[string]any for the records an
// ItemsView lists.
type Surface struct {
	ID                string
	Kind              Kind
	Version, Revision int64
	Markup            []byte
	Values            map[string]any
}

// Hello is what a client says when it connects: its name, the role set
// version it draws, and the device capabilities it can run.
type Hello struct {
	Client         string
	RoleSetVersion int
	Capabilities   []string
}

// Config is the host's side of a session.
//
// OnCommand runs for each serve:Command an act fired, in the order they
// fired. It runs on the goroutine that called Apply, after the act's
// graph work is done and with no lock held, so it may block and may call
// the Session. It must not read prop properties: it runs outside the
// graph lock (see the package doc). The first error it returns is
// Apply's error. Styles resolves Style="name" attributes.
//
// Values grants value namespaces, by URI, to this surface's markup, which
// has none otherwise. A provider's functions run in the session, and what
// they give goes to the client, so one that reads the host, as env does,
// gives the markup's author what it reads. Sessions run side by side: a
// provider given to more than one must be safe for concurrent use. Open
// refuses a URI of gooey's own: ServeURI, one under CapabilityURIPrefix,
// markup.XNamespace and the default namespace.
type Config struct {
	OnCommand func(surfaceID, name string, args []string) error
	Styles    map[string]render.Style
	Values    map[string]markup.ValueProvider
}

// The namespace URIs a served document may declare. ServeURI grants
// Command; CapabilityURIPrefix plus a capability the client's hello
// lists grants that capability's proxy namespace.
const (
	ServeURI            = "wonderforge.io/gooey/serve"
	CapabilityURIPrefix = "wonderforge.io/gooey/cap/"
)

// gooeyURI is the default namespace a served document may declare.
const gooeyURI = "wonderforge.io/gooey/2026"

// MaxPendingRequests is how many capability requests a session holds
// unanswered. An act that would make one more is refused with an error.
const MaxPendingRequests = 64

var (
	// ErrStale is the error of an act on a node that is not in the
	// current tree. Its Result holds the current snapshot.
	ErrStale = errors.New("serve: the act's node is not in the current tree")
	// ErrUnknownRequest is the error of a capability result whose
	// request ID the session never issued or has already answered.
	ErrUnknownRequest = errors.New("serve: unknown or answered capability request")
	// ErrClosed is the error of an act on a closed session.
	ErrClosed = errors.New("serve: the session is closed")
	// ErrRefused is what errors.Is finds in a refusal the client caused,
	// whose text says why and is safe to show the client. From Apply: an
	// act on a node that has no such action or is disabled, a value that
	// does not parse or is out of range, a binding that is not settable,
	// and too many unanswered capability requests. From Open: only a
	// client on an old role set and a capability namespace the hello does
	// not list. Validate's refusals are ErrRefused when Validate is called
	// directly, but at Open the markup is the host's: Open reports its
	// refusal as the host's fault, not as ErrRefused. Any other error is
	// the host's or the server's.
	ErrRefused = errors.New("serve: refused")
)

// refusedError is an error that Is ErrRefused and unwraps to its cause.
type refusedError struct{ err error }

func (e *refusedError) Error() string        { return e.err.Error() }
func (e *refusedError) Unwrap() error        { return e.err }
func (e *refusedError) Is(target error) bool { return target == ErrRefused }

func refuse(format string, a ...any) error {
	return &refusedError{fmt.Errorf(format, a...)}
}

// graphMu serializes property graph work across every session in the
// process. Package prop keeps its evaluation stack in a package
// variable and has no locking, so two sessions' goroutines must never
// evaluate at the same time. Each session's goroutine holds graphMu
// while it drains its Dispatcher.
var graphMu sync.Mutex

// Session is one surface built headless for one client. It holds the
// component tree, the property graph and the last tree sent.
//
// The graph belongs to the session's own goroutine. Every method posts
// its work on the session's Dispatcher and waits for that goroutine to
// run it, so the methods are safe to call from any goroutine; calls run
// one at a time. A panic in that work closes the session and is the
// method's error; the process keeps running.
type Session struct {
	id    string
	kind  Kind
	hello Hello
	cfg   Config
	disp  *gooey.Dispatcher
	// async is the Dispatcher the document's handlers post on
	// (markup.Target.Deliver, from any goroutine). It is not disp, so the
	// session knows when work that was not a caller's changed the graph.
	async *gooey.Dispatcher

	callMu  sync.Mutex
	quit    chan struct{}
	stopped chan struct{}
	once    sync.Once

	// Owned by the session's goroutine. src is the markup that root was
	// built from.
	src     []byte
	root    gooey.Component
	names   map[gooey.Component]string
	handles map[string]any
	tree    *Node
	// targets are the action targets of tree, from the same build.
	targets map[string]actTarget
	// dirty says a handler's result reached the graph after tree and
	// targets were built, so neither describes the graph.
	dirty    bool
	rev      int64
	actNode  string
	actErr   error
	calls    []commandCall
	requests []CapabilityRequest
	pending  map[string]pendingRequest
	nextReq  int64
}

// commandCall is one serve:Command an act fired, run after the act.
type commandCall struct {
	name string
	args []string
}

// newSession is a session with no surface and no goroutine yet.
func newSession(id string, cfg Config) *Session {
	return &Session{
		id: id, cfg: cfg, disp: gooey.NewDispatcher(), async: gooey.NewDispatcher(),
		quit: make(chan struct{}), stopped: make(chan struct{}),
		pending: map[string]pendingRequest{},
	}
}

// Open builds s for the client that sent h and starts its session.
//
// It refuses a client whose role set is older than RoleSetVersion, a
// document that declares a namespace other than the default Gooey
// namespace, ServeURI, CapabilityURIPrefix plus a capability in h and those
// of cfg.Values, markup that Validate refuses, and a value of a type Surface does not
// list. The session is sealed: the namespaces it grants are its own, and
// it reaches no namespace registered process-wide (markup.Context
// Sealed).
func Open(s Surface, h Hello, cfg Config) (*Session, error) {
	if h.RoleSetVersion < RoleSetVersion {
		return nil, refuse("serve: client %q draws role set v%d; this server needs role set v%d", h.Client, h.RoleSetVersion, RoleSetVersion)
	}
	for uri, p := range cfg.Values {
		if p == nil {
			return nil, fmt.Errorf("serve: Config.Values grants %q with no provider", uri)
		}
		if uri == ServeURI || uri == gooeyURI || uri == markup.XNamespace || strings.HasPrefix(uri, CapabilityURIPrefix) {
			return nil, fmt.Errorf("serve: Config.Values grants %q, which is one of gooey's own namespaces", uri)
		}
	}
	if err := checkNamespaces(s.Markup, h, cfg); err != nil {
		return nil, err
	}
	ss := newSession(s.ID, cfg)
	ss.kind, ss.hello, ss.rev = s.Kind, h, s.Revision
	go ss.loop()
	var err error
	rerr := ss.run(func() {
		var b built
		if b, err = ss.buildOver(s.Markup, s.Values); err != nil {
			// The surface is the host's, its markup and its values, not
			// the client's: the error is no refusal of the client, and
			// its chain is cut.
			err = fmt.Errorf("serve: the surface cannot be built: %s", err)
			return
		}
		ss.show(s.Markup, b)
		ss.tree, ss.targets = treeAndTargets(ss.root, ss.names)
	})
	if rerr != nil {
		err = rerr
	}
	if err != nil {
		ss.Close()
		return nil, err
	}
	return ss, nil
}

// checkNamespaces refuses a document that declares, on any element, a
// namespace the session does not grant.
func checkNamespaces(src []byte, h Hello, cfg Config) error {
	granted := map[string]bool{ServeURI: true}
	for uri := range cfg.Values {
		granted[uri] = true
	}
	for _, c := range h.Capabilities {
		if c != "" {
			granted[CapabilityURIPrefix+c] = true
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, err := dec.RawToken()
		if err != nil {
			// The end of the document, or a syntax error that Validate
			// reports with markup's own message.
			return nil
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		for _, a := range el.Attr {
			switch {
			case a.Name.Space == "" && a.Name.Local == "xmlns":
				if a.Value != gooeyURI {
					return fmt.Errorf("serve: <%s> declares the default namespace %q; a served document may declare only %q", el.Name.Local, a.Value, gooeyURI)
				}
			case a.Name.Space == "xmlns":
				if !granted[a.Value] {
					if !strings.HasPrefix(a.Value, CapabilityURIPrefix) {
						return fmt.Errorf("serve: <%s> declares xmlns:%s=%q, which a served document may not declare", el.Name.Local, a.Name.Local, a.Value)
					}
					return refuse("serve: <%s> declares xmlns:%s=%q, which this session does not grant; a served document may declare %s, %s<capability> for a capability the client listed, and what the host grants in Config.Values", el.Name.Local, a.Name.Local, a.Value, ServeURI, CapabilityURIPrefix)
				}
			}
		}
	}
}

// context builds a fresh sealed binding context over vals, and the handles
// that hold them. It runs on the session's goroutine.
func (s *Session) context(vals map[string]any) (*markup.Context, map[string]any, error) {
	handles, values := map[string]any{}, map[string]any{}
	for k, v := range vals {
		switch x := v.(type) {
		case string:
			handles[k] = prop.NewSource(x)
		case int:
			handles[k] = prop.NewSource(x)
		case int64:
			handles[k] = prop.NewSource(x)
		case bool:
			handles[k] = prop.NewSource(x)
		case float64:
			handles[k] = prop.NewSource(x)
		case []map[string]any:
			p := prop.NewSource(copyRecords(x))
			handles[k] = p
			values[k] = components.RecordsSource(p)
			continue
		default:
			return nil, nil, fmt.Errorf("serve: value %q is %T; a surface value is a string, int, int64, bool, float64 or []map[string]any", k, v)
		}
		values[k] = handles[k]
	}
	providers := map[string]markup.HandlerProvider{ServeURI: serveNamespace{s}}
	for _, c := range s.hello.Capabilities {
		if c != "" {
			providers[CapabilityURIPrefix+c] = capabilityNamespace{s, c}
		}
	}
	return &markup.Context{Values: values, Styles: s.cfg.Styles, Providers: providers, ValueProviders: s.cfg.Values, Dispatcher: s.async, Sealed: true}, handles, nil
}

// copyRecords copies a records slice and each of its rows.
func copyRecords(rs []map[string]any) []map[string]any {
	if rs == nil {
		return nil
	}
	out := make([]map[string]any, len(rs))
	for i, r := range rs {
		out[i] = maps.Clone(r)
	}
	return out
}

// Snapshot returns the current tree and its revision. The tree is
// shared: do not change it. After Close it returns nil and 0.
//
// A handler's result that arrived since the last act is in it, at a
// revision of its own, so Snapshot and Values describe the same state. A
// client that was not sent this snapshot sees its next Result's Revision
// go up by more than one: its Ops start from a tree the client does not
// have, and it needs a snapshot.
func (s *Session) Snapshot() (*Node, int64) {
	var n *Node
	var rev int64
	s.run(func() {
		s.deliver()
		if s.dirty {
			s.refresh()
		}
		n, rev = s.tree, s.rev
	})
	return n, rev
}

// pendingRequest is one unanswered capability request: the request the
// client was sent, the call's `into` target, and its order.
type pendingRequest struct {
	req    CapabilityRequest
	target markup.Target
	seq    int64
}

// Pending returns the capability requests that are not answered yet, in
// the order they were made. Otherwise a request reaches the client only
// in the diff of the act that made it, so a client that resyncs from a
// snapshot would never see it. After Close it returns nil.
func (s *Session) Pending() []CapabilityRequest {
	var ps []pendingRequest
	s.run(func() { ps = slices.Collect(maps.Values(s.pending)) })
	slices.SortFunc(ps, func(a, b pendingRequest) int { return cmp.Compare(a.seq, b.seq) })
	var out []CapabilityRequest
	for _, p := range ps {
		r := p.req
		r.Args = slices.Clone(r.Args)
		out = append(out, r)
	}
	return out
}

// Values returns a copy of the surface's current values, the ones a
// host stores to rebuild the session: the same keys and types Open was
// given. After Close it returns nil.
func (s *Session) Values() map[string]any {
	var out map[string]any
	s.run(func() { out = s.values() })
	return out
}

func (s *Session) values() map[string]any {
	out := make(map[string]any, len(s.handles))
	for k, h := range s.handles {
		switch p := h.(type) {
		case *prop.Property[string]:
			out[k] = p.Get()
		case *prop.Property[int]:
			out[k] = p.Get()
		case *prop.Property[int64]:
			out[k] = p.Get()
		case *prop.Property[bool]:
			out[k] = p.Get()
		case *prop.Property[float64]:
			out[k] = p.Get()
		case *prop.Property[[]map[string]any]:
			out[k] = copyRecords(p.Get())
		}
	}
	return out
}

// Close stops the session's goroutine and waits for it. Work still
// queued when the goroutine next looks is dropped; a batch of work it has
// already taken off the queue runs to its end. Safe to call more than
// once and from any goroutine but the session's own.
func (s *Session) Close() {
	s.stop()
	<-s.stopped
}

func (s *Session) stop() { s.once.Do(func() { close(s.quit) }) }

// loop is the session's goroutine: it drains both Dispatchers, holding
// graphMu, until Close.
func (s *Session) loop() {
	defer close(s.stopped)
	for {
		select {
		case <-s.quit:
			return
		case <-s.disp.Wake():
		case <-s.async.Wake():
		}
		// With both ready, select picks either one, so a closed session
		// can get here with work still queued. Close drops that work.
		if s.closed() {
			return
		}
		s.drain()
	}
}

// closed reports whether the session was told to stop, by Close or by a
// panic. The goroutine may still be on its way out.
func (s *Session) closed() bool {
	select {
	case <-s.quit:
		return true
	default:
		return false
	}
}

func (s *Session) drain() {
	graphMu.Lock()
	defer graphMu.Unlock()
	s.deliver()
	s.disp.Drain()
}

// deliver runs the work handlers posted and marks the tree and targets
// out of date when there was any. It returns how many it ran.
func (s *Session) deliver() int {
	n := s.async.Drain()
	if n > 0 {
		s.dirty = true
	}
	return n
}

// run posts fn to the session's goroutine and waits for it. It returns
// ErrClosed, without running fn, when the session is closed. A panic in
// fn closes the session and is run's error.
func (s *Session) run(fn func()) error {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	if s.closed() {
		return ErrClosed
	}
	done := make(chan error, 1)
	s.disp.Post(func() {
		depth := prop.EvalDepth()
		defer func() {
			if r := recover(); r != nil {
				prop.ResetEval(depth)
				s.stop()
				done <- fmt.Errorf("serve: session %q closed after a panic: %v", s.id, r)
			}
		}()
		fn()
		done <- nil
	})
	select {
	case err := <-done:
		return err
	case <-s.stopped:
		select {
		case err := <-done:
			return err
		default:
			return ErrClosed
		}
	}
}

// settle runs the work handlers posted while an act ran (an `into`
// target's Set, for one), so the tree read next includes it. It runs on
// the session's goroutine.
func (s *Session) settle() {
	for s.deliver() > 0 {
	}
}
