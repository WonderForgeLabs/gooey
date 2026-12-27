package grpc

import (
	"container/list"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	controlv1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/control/v1"
	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

// ErrSurfaceNotFound is what a resolve function returns for a surface
// id the host does not store. The server answers NOT_FOUND.
var ErrSurfaceNotFound = errors.New("grpc: no such surface")

// maxServeHistory is how many acts' diffs (a count of diffs, not bytes)
// a session keeps for Get. A client further behind gets a snapshot.
const maxServeHistory = 64

// Defaults of a ServeServer's session limits.
const (
	DefaultSessionTTL            = 10 * time.Minute
	DefaultMaxSessions           = 1024
	DefaultMaxSessionsPerSurface = 8
)

// ServeOption sets a limit of a ServeServer. A limit must be positive:
// NewServeServer panics on one that is not.
type ServeOption func(*ServeServer)

// WithSessionTTL sets how long a session may go unused before the server
// drops it. A later call with its id is FAILED_PRECONDITION. The default
// is DefaultSessionTTL.
func WithSessionTTL(d time.Duration) ServeOption { return func(s *ServeServer) { s.ttl = d } }

// WithMaxSessions sets how many sessions the server holds in all. An Open
// at the limit is RESOURCE_EXHAUSTED; it never drops another surface's
// session. The default is DefaultMaxSessions.
func WithMaxSessions(n int) ServeOption { return func(s *ServeServer) { s.max = n } }

// WithMaxSessionsPerSurface sets how many sessions one surface holds. An
// Open past the limit drops that surface's own least recently used
// session. The default is DefaultMaxSessionsPerSurface.
func WithMaxSessionsPerSurface(n int) ServeOption { return func(s *ServeServer) { s.perSurface = n } }

// WithOnChange sets fn, which the server calls after each act that moves
// a session's revision: with the Act's context, the session's surface
// id, the session's values after the act (serve.Session.Values) and its
// new revision. fn runs on the goroutine of the Act call, after the act.
//
// A host stores the values and the revision together, and its resolve
// returns both, the revision as Surface.Revision: a session counts on from
// there. Calls for one session come in revision order, one at a time, so
// each call replaces what is stored. Do not compare revisions to choose
// what to keep. Two live sessions on one surface count separately and each
// reports all of its values, so the last call wins, and the other
// session's edits are lost.
//
// The session's next act waits until fn returns or its own context ends;
// one that gives up has changed nothing. fn may call the server's Get. An
// Act on the same session from fn waits for fn itself, so it can only fail
// when its context ends.
//
// A handler's result that arrives between acts can move the revision at a
// Get or a stale act, and neither calls fn. The next act that changes
// something reports that result's values with its own.
//
// ctx ends when the client goes away. Write to a store with
// context.WithoutCancel(ctx), or a client that disconnects can lose the
// write.
func WithOnChange(fn func(ctx context.Context, surfaceID string, values map[string]any, revision int64)) ServeOption {
	return func(s *ServeServer) { s.onChange = fn }
}

// withClock sets the server's clock, for tests.
func withClock(now func() time.Time) ServeOption { return func(s *ServeServer) { s.now = now } }

// ServeServer is the gooey.serve.v1 server over a host's store.
type ServeServer struct {
	servev1.UnimplementedServeServiceServer
	resolve    func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error)
	authorize  func(ctx context.Context, surfaceID string) error
	onChange   func(ctx context.Context, surfaceID string, values map[string]any, revision int64)
	ttl        time.Duration
	max        int
	perSurface int
	now        func() time.Time

	done, stopped chan struct{} // of the janitor
	once          sync.Once

	// setMu puts SetValues calls in one order for every session. It is
	// taken before mu.
	setMu sync.Mutex

	mu        sync.Mutex
	shut      bool
	live      map[string]*serveEntry
	byUse     *list.List            // every session, most recently used first
	bySurface map[string]*list.List // each surface's sessions, most recently used first
	opening   map[*serveOpening]struct{}
}

// serveOpening is an Open between its call of resolve and its session's
// going live. SetValues leaves its values here too, because resolve may
// have read the host's store just before the host changed it.
type serveOpening struct {
	surfaceID string
	// sets holds the calls in order, each with its names and types. A
	// session takes or refuses a call by those alone, so a call replaces
	// an earlier one that has the same: only the kinds of call a host
	// makes take room here, however long resolve takes. Guarded by the
	// server's mu.
	sets []openSet
}

type openSet struct {
	kind   string
	values map[string]any
}

// keep adds a call of SetValues. It does not merge two that differ in kind,
// because one of them may be refused, and is then refused whole.
func (o *serveOpening) keep(values map[string]any) {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(values)) {
		fmt.Fprintf(&b, "%q %T\n", k, values[k])
	}
	kind := b.String()
	o.sets = slices.DeleteFunc(o.sets, func(c openSet) bool { return c.kind == kind })
	o.sets = append(o.sets, openSet{kind, cloneValues(values)})
}

// NewServeServer returns the gooey.serve.v1 server.
//
// resolve returns the stored surface for an id and the Config of its
// session. It runs on every Open, so a client never sends markup or
// values (docs/specs/2026-12-19-serve-contract.md). Return
// ErrSurfaceNotFound for an unknown id; a gRPC status error is passed
// through; any other error is INTERNAL with no detail on the wire.
//
// authorize says whether the caller of ctx may use the surface. It must
// not be nil (NewServeServer panics). Open, Get and Act call it first,
// and Get and Act call it with the surface of the session their session
// id names. A gRPC status error is passed through; any other error is
// PERMISSION_DENIED with a generic message.
//
// Each Open starts its own session and returns a session id that is
// unguessable. Several clients may hold sessions on one surface. A
// session ends on Dismissed, after the session TTL without a call, when a
// surface holds more than its maximum (that surface's least recently used
// goes) and on Close. At the server's maximum an Open is refused.
// Sessions past the TTL are swept at each call and by a janitor on a
// ticker, which Close stops. An Open after Close is UNAVAILABLE.
//
// WithOnChange tells the host of each act that moved a session's
// revision, with the session's values, so the host can store them.
//
// Known limits, accepted (#610). On a surface that several people may
// open, one caller's Opens can drop another caller's session, because the
// per-surface limit evicts that surface's least recently used session
// whoever owns it. An authorized caller can fill the server's limit, so
// other callers' Opens are refused, because there is no quota per
// principal. A host binds each surface to one person, so that only they
// can open it.
//
// The server reads the host's store only at Open. A value the host changes
// later reaches the open sessions through SetValues; other markup reaches a
// client only through a new Open. Capability requests live in
// the session's memory, so a request is lost when its session is evicted
// or the server restarts, and a session that a host rebuilds from stored
// values holds none.
func NewServeServer(
	resolve func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error),
	authorize func(ctx context.Context, surfaceID string) error,
	opts ...ServeOption,
) *ServeServer {
	if resolve == nil || authorize == nil {
		panic("grpc.NewServeServer: resolve and authorize must not be nil")
	}
	s := &ServeServer{resolve: resolve, authorize: authorize,
		ttl: DefaultSessionTTL, max: DefaultMaxSessions, perSurface: DefaultMaxSessionsPerSurface,
		now: time.Now, done: make(chan struct{}), stopped: make(chan struct{}),
		live: map[string]*serveEntry{}, byUse: list.New(), bySurface: map[string]*list.List{},
		opening: map[*serveOpening]struct{}{}}
	for _, o := range opts {
		o(s)
	}
	if s.ttl <= 0 || s.max <= 0 || s.perSurface <= 0 {
		panic("grpc.NewServeServer: the session TTL and limits must be positive")
	}
	go s.janitor()
	return s
}

// janitor sweeps idle sessions on a ticker until Close.
func (s *ServeServer) janitor() {
	defer close(s.stopped)
	every := min(s.ttl, time.Minute)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.mu.Lock()
			dropped := s.sweep(s.now())
			s.mu.Unlock()
			closeAll(dropped)
		}
	}
}

func closeAll(es []*serveEntry) {
	for _, e := range es {
		e.sess.Close()
	}
}

// serveEntry is one session: its serve.Session and the diffs of its recent
// steps. mu makes acts and Gets run one at a time. histMu guards the
// history, and is held across a SetValues and across a Get's reading of the
// tree with its history, so that the two agree. It is not mu, because a
// host's OnCommand runs inside an act, with mu held, and may call
// SetValues. It is taken after mu, never before it, and no host code runs
// while it is held.
//
// notify is a one-slot lock, held across an act AND its onChange call, so
// that those calls come in revision order. It is a channel so that a wait
// for it ends with the waiter's context. It is taken before mu, never while
// holding it: an act that waited for notify with mu held would block a Get
// from the hook that it waits for. It is nil on a server with no onChange.
type serveEntry struct {
	surfaceID string
	surface   *servev1.Surface
	sess      *serve.Session

	// Guarded by the server's mu.
	lastUsed time.Time
	id       string
	useElem  *list.Element
	surfElem *list.Element

	notify chan struct{}

	mu sync.Mutex

	histMu   sync.Mutex
	history  []*servev1.Diff // in revision order
	answered map[string]bool
}

// Close stops the janitor and ends every session, and waits for both. Like
// serve.Session.Close, it must not be called on a session's own goroutine.
func (s *ServeServer) Close() {
	s.once.Do(func() { close(s.done) })
	s.mu.Lock()
	s.shut = true
	live := s.live
	s.live = map[string]*serveEntry{}
	s.byUse.Init()
	s.bySurface = map[string]*list.List{}
	s.mu.Unlock()
	for _, e := range live {
		e.sess.Close()
	}
	<-s.stopped
}

func (s *ServeServer) denied(ctx context.Context, surfaceID string) error {
	err := s.authorize(ctx, surfaceID)
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	return status.Error(codes.PermissionDenied, "not permitted")
}

func (s *ServeServer) Open(ctx context.Context, req *servev1.OpenRequest) (*servev1.OpenResponse, error) {
	if err := s.denied(ctx, req.GetSurfaceId()); err != nil {
		return nil, err
	}
	h := req.GetHello()
	if req.GetSurfaceId() == "" || h == nil {
		return nil, status.Error(codes.InvalidArgument, "an open request needs a surface_id and a hello")
	}
	if err := s.admits(req.SurfaceId); err != nil {
		return nil, err
	}
	o := s.beginOpen(req.SurfaceId)
	defer s.endOpen(o)
	surf, cfg, err := s.resolve(ctx, req.SurfaceId)
	if err != nil {
		if errors.Is(err, ErrSurfaceNotFound) {
			return nil, status.Errorf(codes.NotFound, "no surface %q", req.SurfaceId)
		}
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, status.Error(codes.Internal, "the surface could not be loaded")
	}
	if surf.ID == "" {
		surf.ID = req.SurfaceId
	}
	if surf.ID != req.SurfaceId {
		return nil, status.Error(codes.Internal, "the surface could not be loaded")
	}
	sess, err := serve.Open(surf, serve.Hello{Client: h.Client, RoleSetVersion: int(h.RoleSetVersion), Capabilities: h.Capabilities}, cfg)
	if err != nil {
		if errors.Is(err, serve.ErrRefused) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, status.Error(codes.Internal, "the surface could not be opened")
	}
	id, err := newSessionID()
	if err != nil {
		sess.Close()
		return nil, status.Error(codes.Internal, "the session could not be started")
	}
	e := &serveEntry{
		surfaceID: surf.ID,
		surface:   &servev1.Surface{Id: surf.ID, Kind: string(surf.Kind), Version: surf.Version},
		sess:      sess,
		answered:  map[string]bool{},
	}
	if s.onChange != nil {
		e.notify = make(chan struct{}, 1)
	}
	// Held from before the session is live until it holds what the host set
	// meanwhile, so that a later SetValues comes after those.
	e.histMu.Lock()
	dropped, sets, err := s.add(id, e, o)
	for _, c := range sets {
		// A refused call is no fault of the client's. It changes nothing,
		// as in a session that is live.
		sess.SetValues(c.values)
	}
	tree, rev := sess.Snapshot()
	e.histMu.Unlock()
	closeAll(dropped)
	if err == nil && tree == nil {
		// Another Open, or Close, dropped it already.
		err = status.Error(codes.Unavailable, "the session ended as it opened; try again")
	}
	if err != nil {
		s.end(id, e)
		return nil, err
	}
	return &servev1.OpenResponse{SessionId: id, Snapshot: e.snapshot(tree, rev)}, nil
}

func (s *ServeServer) Get(ctx context.Context, req *servev1.GetRequest) (*servev1.GetResponse, error) {
	e, err := s.use(ctx, req.GetSessionId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.histMu.Lock()
	defer e.histMu.Unlock()
	tree, rev := e.sess.Snapshot()
	if tree == nil {
		return nil, s.closed(req.SessionId, e)
	}
	if req.SinceRevision != nil {
		if d, ok := e.since(*req.SinceRevision, rev); ok {
			return &servev1.GetResponse{Result: &servev1.GetResponse_Diff{Diff: d}}, nil
		}
	}
	return &servev1.GetResponse{Result: &servev1.GetResponse_Snapshot{Snapshot: e.snapshot(tree, rev)}}, nil
}

func (s *ServeServer) Act(ctx context.Context, req *servev1.ActRequest) (*servev1.ActResponse, error) {
	e, err := s.use(ctx, req.GetSessionId())
	if err != nil {
		return nil, err
	}
	a, err := actFromProto(req.GetAct(), e.surfaceID)
	if err != nil {
		return nil, err
	}
	if e.notify != nil {
		select {
		case e.notify <- struct{}{}:
			defer func() { <-e.notify }()
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	resp, change, err := s.act(req.SessionId, e, a)
	if change != nil {
		s.onChange(ctx, e.surfaceID, change.values, change.revision)
	}
	return resp, err
}

// serveChange is what an act that moved the revision tells WithOnChange.
type serveChange struct {
	values   map[string]any
	revision int64
}

// act applies a to e's session, holding e.mu. change is set when the act
// moved the revision and the server has an onChange.
func (s *ServeServer) act(id string, e *serveEntry, a serve.Act) (*servev1.ActResponse, *serveChange, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	res, err := e.sess.Apply(a)
	switch {
	case errors.Is(err, serve.ErrStale):
		return &servev1.ActResponse{Result: &servev1.ActResponse_StaleSnapshot{StaleSnapshot: e.snapshot(res.Snapshot, res.Revision)}}, nil, nil
	case errors.Is(err, serve.ErrClosed):
		return nil, nil, s.closed(id, e)
	case errors.Is(err, serve.ErrUnknownRequest):
		return nil, nil, status.Error(codes.NotFound, err.Error())
	}
	// The act ran even when the host's command failed, so its diff is
	// kept for Get, and the host told, before the error is answered.
	e.histMu.Lock()
	d := e.record(e.surfaceID, res)
	if a.CapabilityResult != nil {
		e.answered[a.CapabilityResult.RequestID] = true
	}
	e.histMu.Unlock()
	var change *serveChange
	if s.onChange != nil && d.ToRevision != d.FromRevision {
		if vals := e.sess.Values(); vals != nil {
			change = &serveChange{values: vals, revision: d.ToRevision}
		}
	}
	if err != nil {
		if errors.Is(err, serve.ErrRefused) {
			return nil, change, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, change, status.Error(codes.Internal, "the act failed")
	}
	if a.Dismissed {
		s.end(id, e)
	}
	return &servev1.ActResponse{Result: &servev1.ActResponse_Diff{Diff: d}}, change, nil
}

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

var (
	errServeFull   = status.Error(codes.ResourceExhausted, "the server holds as many sessions as it allows; try again later")
	errServeClosed = status.Error(codes.Unavailable, "the server is closed")
)

// admits reports why an Open of surfaceID would be refused now, before
// it resolves the surface or builds a session: the server is closed, or
// at its limit. It sweeps first. add checks both again, for an Open that
// races a Close or another Open.
func (s *ServeServer) admits(surfaceID string) error {
	s.mu.Lock()
	dropped := s.sweep(s.now())
	var err error
	switch {
	case s.shut:
		err = errServeClosed
	case len(s.live) >= s.max && s.surfaceLen(surfaceID) < s.perSurface:
		err = errServeFull
	}
	s.mu.Unlock()
	closeAll(dropped)
	return err
}

func (s *ServeServer) surfaceLen(surfaceID string) int {
	if l := s.bySurface[surfaceID]; l != nil {
		return l.Len()
	}
	return 0
}

// add holds e under id. It returns the sessions it dropped, and a
// status error when the server is at its limit or closed and e is not
// held. A surface at its own limit drops its least recently used
// session; no other surface loses one.
//
// o is e's opening, which ends here: add returns the calls of SetValues since
// it began, and from now on SetValues finds e itself.
func (s *ServeServer) add(id string, e *serveEntry, o *serveOpening) ([]*serveEntry, []openSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	dropped := s.sweep(now)
	if s.shut {
		return dropped, nil, errServeClosed
	}
	sl := s.bySurface[e.surfaceID]
	if sl == nil {
		sl = list.New()
		s.bySurface[e.surfaceID] = sl
	}
	if sl.Len() >= s.perSurface {
		old := sl.Back().Value.(*serveEntry)
		s.remove(old)
		dropped = append(dropped, old)
	} else if len(s.live) >= s.max {
		if sl.Len() == 0 {
			delete(s.bySurface, e.surfaceID)
		}
		return dropped, nil, errServeFull
	}
	e.id, e.lastUsed = id, now
	e.useElem = s.byUse.PushFront(e)
	e.surfElem = sl.PushFront(e)
	s.live[id] = e
	delete(s.opening, o)
	return dropped, o.sets, nil
}

func (s *ServeServer) beginOpen(surfaceID string) *serveOpening {
	o := &serveOpening{surfaceID: surfaceID}
	s.mu.Lock()
	s.opening[o] = struct{}{}
	s.mu.Unlock()
	return o
}

func (s *ServeServer) endOpen(o *serveOpening) {
	s.mu.Lock()
	delete(s.opening, o)
	s.mu.Unlock()
}

// SetValues gives every open session of the surface new values, such as a
// status page's readings. A client sees them the next time it calls Get, as
// a diff, with nobody acting; the page of grpc/web calls it every two
// seconds.
//
// values holds the ones that change, as serve.Session.SetValues says. A
// surface nobody has open is no error: its next Open reads the host's
// store. So change the store first and call SetValues after: then a session
// that opens at the same moment has the new values too.
//
// The error joins those of the sessions that refused the values, for a name
// or a type the surface was not opened with. Such a session keeps what it
// had, and the others are set all the same. A session that is opening does
// the same, but has no way to report it.
//
// Calls run one at a time, in one order for every session. It does not call
// WithOnChange's hook, because the host knows what it set, and it does not
// keep a session that nobody uses from timing out. It may be called from
// anywhere, OnCommand and that hook included.
func (s *ServeServer) SetValues(surfaceID string, values map[string]any) error {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	var live []*serveEntry
	s.mu.Lock()
	for o := range s.opening {
		if o.surfaceID == surfaceID {
			o.keep(values)
		}
	}
	if sl := s.bySurface[surfaceID]; sl != nil {
		for el := sl.Front(); el != nil; el = el.Next() {
			live = append(live, el.Value.(*serveEntry))
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, e := range live {
		if err := e.setValues(values); err != nil && !errors.Is(err, serve.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (e *serveEntry) setValues(values map[string]any) error {
	e.histMu.Lock()
	defer e.histMu.Unlock()
	res, err := e.sess.SetValues(values)
	if err == nil {
		e.record(e.surfaceID, res)
	}
	return err
}

// cloneValues copies what a caller of SetValues may change after the call.
func cloneValues(values map[string]any) map[string]any {
	out := maps.Clone(values)
	for k, v := range out {
		if rows, ok := v.([]map[string]any); ok {
			rows = slices.Clone(rows)
			for i, r := range rows {
				rows[i] = maps.Clone(r)
			}
			out[k] = rows
		}
	}
	return out
}

// remove takes e out of every index. The caller holds mu.
func (s *ServeServer) remove(e *serveEntry) {
	delete(s.live, e.id)
	s.byUse.Remove(e.useElem)
	if sl := s.bySurface[e.surfaceID]; sl != nil {
		sl.Remove(e.surfElem)
		if sl.Len() == 0 {
			delete(s.bySurface, e.surfaceID)
		}
	}
}

// sweep drops the sessions idle past the TTL, oldest first. The caller
// holds mu.
func (s *ServeServer) sweep(now time.Time) []*serveEntry {
	var dropped []*serveEntry
	for b := s.byUse.Back(); b != nil; b = s.byUse.Back() {
		e := b.Value.(*serveEntry)
		if now.Sub(e.lastUsed) <= s.ttl {
			break
		}
		s.remove(e)
		dropped = append(dropped, e)
	}
	return dropped
}

// use finds the live session id names, authorizes the caller for its
// surface and marks it used.
func (s *ServeServer) use(ctx context.Context, id string) (*serveEntry, error) {
	s.mu.Lock()
	dropped := s.sweep(s.now())
	e := s.live[id]
	s.mu.Unlock()
	closeAll(dropped)
	if e == nil {
		return nil, status.Error(codes.FailedPrecondition, "the session is not live; call Open")
	}
	if err := s.denied(ctx, e.surfaceID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.live[id] != e {
		s.mu.Unlock()
		return nil, status.Error(codes.FailedPrecondition, "the session is not live; call Open")
	}
	e.lastUsed = s.now()
	s.byUse.MoveToFront(e.useElem)
	if sl := s.bySurface[e.surfaceID]; sl != nil {
		sl.MoveToFront(e.surfElem)
	}
	s.mu.Unlock()
	return e, nil
}

// end drops e as the session of id, if it still is, and closes it.
func (s *ServeServer) end(id string, e *serveEntry) {
	s.mu.Lock()
	if s.live[id] == e {
		s.remove(e)
	}
	s.mu.Unlock()
	e.sess.Close()
}

func (s *ServeServer) closed(id string, e *serveEntry) error {
	s.end(id, e)
	return status.Error(codes.FailedPrecondition, "the session is closed; call Open")
}

// snapshot answers with the tree n at rev and the requests the session
// still waits on, so a client that resyncs from it can answer them.
func (e *serveEntry) snapshot(n *serve.Node, rev int64) *servev1.Snapshot {
	return &servev1.Snapshot{Surface: e.surface, Node: nodeToServeProto(n), Revision: rev, Requests: requestsToServeProto(e.sess.Pending())}
}

func requestsToServeProto(rs []serve.CapabilityRequest) []*servev1.CapabilityRequest {
	var out []*servev1.CapabilityRequest
	for _, r := range rs {
		args := slices.Clone(r.Args)
		for i, a := range args {
			args[i] = wireText(a)
		}
		out = append(out, &servev1.CapabilityRequest{
			RequestId: r.RequestID, Capability: r.Capability, Fn: r.Fn, NodeId: r.NodeID, Args: args,
		})
	}
	return out
}

// record turns a step's Result into its Diff, which an act answers with,
// and keeps it when the revision moved. The caller holds histMu.
func (e *serveEntry) record(id string, res serve.Result) *servev1.Diff {
	d := &servev1.Diff{SurfaceId: id, FromRevision: res.Revision, ToRevision: res.Revision}
	if len(res.Ops) == 0 && len(res.Requests) == 0 {
		return d
	}
	// A revision moves on by one for an act that changes something.
	d.FromRevision = res.Revision - 1
	for _, o := range res.Ops {
		d.Ops = append(d.Ops, opToServeProto(o))
	}
	d.Requests = requestsToServeProto(res.Requests)
	// In its place, not at the end: a SetValues that the act's own command
	// made is recorded before the act is.
	i := len(e.history)
	for i > 0 && e.history[i-1].FromRevision > d.FromRevision {
		i--
	}
	e.history = slices.Insert(e.history, i, d)
	if len(e.history) > maxServeHistory {
		// Copy into place and clear the tail: a resliced front would
		// keep the dropped diffs, and the subtrees their inserts hold,
		// in the backing array.
		n := copy(e.history, e.history[len(e.history)-maxServeHistory:])
		clear(e.history[n:])
		e.history = e.history[:n]
		e.pruneAnswered()
	}
	return d
}

// pruneAnswered forgets the answered requests that no kept diff lists.
func (e *serveEntry) pruneAnswered() {
	kept := map[string]bool{}
	for _, d := range e.history {
		for _, r := range d.Requests {
			if e.answered[r.RequestId] {
				kept[r.RequestId] = true
			}
		}
	}
	e.answered = kept
}

// since returns the diff from revision from to the current revision cur,
// when the history holds every step between them.
func (e *serveEntry) since(from, cur int64) (*servev1.Diff, bool) {
	id := e.surfaceID
	if from == cur {
		return &servev1.Diff{SurfaceId: id, FromRevision: cur, ToRevision: cur}, true
	}
	i := -1
	for j, d := range e.history {
		if d.FromRevision == from {
			i = j
			break
		}
	}
	if i < 0 {
		return nil, false
	}
	steps := e.history[i:]
	for j := 1; j < len(steps); j++ {
		if steps[j].FromRevision != steps[j-1].ToRevision {
			return nil, false
		}
	}
	if steps[len(steps)-1].ToRevision != cur {
		return nil, false
	}
	if len(steps) == 1 && len(e.answered) == 0 {
		return steps[0], true
	}
	out := &servev1.Diff{SurfaceId: id, FromRevision: from, ToRevision: cur}
	for _, d := range steps {
		out.Ops = append(out.Ops, d.Ops...)
		for _, r := range d.Requests {
			if !e.answered[r.RequestId] {
				out.Requests = append(out.Requests, r)
			}
		}
	}
	return out, true
}

// actFromProto reads the oneof of an Act into serve's Act.
func actFromProto(req *servev1.Act, surfaceID string) (serve.Act, error) {
	if req.GetSurfaceId() != "" && req.GetSurfaceId() != surfaceID {
		return serve.Act{}, status.Error(codes.InvalidArgument, "the act is for another surface than its session's")
	}
	a := serve.Act{SurfaceID: surfaceID, RevisionSeen: req.GetRevisionSeen(), NodeID: req.GetNodeId()}
	switch v := req.GetAction().(type) {
	case *servev1.Act_Invoke:
		a.Invoke = v.Invoke
	case *servev1.Act_SetValue:
		s := v.SetValue
		a.SetValue = &s
	case *servev1.Act_CapabilityResult:
		if v.CapabilityResult == nil {
			return a, status.Error(codes.InvalidArgument, "the capability_result is empty")
		}
		a.CapabilityResult = &serve.CapabilityResult{RequestID: v.CapabilityResult.RequestId, Value: v.CapabilityResult.Value}
	case *servev1.Act_Dismissed:
		a.Dismissed = true
	}
	if a.Invoke == "" && a.SetValue == nil && a.CapabilityResult == nil && !a.Dismissed {
		return a, status.Error(codes.InvalidArgument, "an act needs exactly one of invoke, set_value, capability_result and dismissed")
	}
	return a, nil
}

// ---- conversions ----

func nodeToServeProto(n *serve.Node) *servev1.Node {
	if n == nil {
		return nil
	}
	out := &servev1.Node{
		Id: n.ID, Role: string(n.Role), Name: wireText(n.Name),
		Value:   serveValueToProto(n.Value),
		States:  statesToServeProto(n.States),
		Hints:   hintsToServeProto(n.Hints),
		Actions: actionsToServeProto(n.Actions),
		Style:   n.Style,
	}
	for _, c := range n.Children {
		out.Children = append(out.Children, nodeToServeProto(c))
	}
	return out
}

func statesToServeProto(s gooey.States) *servev1.States {
	return &servev1.States{Disabled: s.Disabled, Checked: s.Checked, Selected: s.Selected, Busy: s.Busy, Invalid: wireText(s.Invalid)}
}

func actionsToServeProto(as []serve.Action) []*servev1.Action {
	var out []*servev1.Action
	for _, a := range as {
		out = append(out, &servev1.Action{Kind: a.Kind, Name: a.Name})
	}
	return out
}

func hintsToServeProto(h map[string]any) map[string]*controlv1.TypedValue {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]*controlv1.TypedValue, len(h))
	for k, v := range h {
		if tv := serveValueToProto(v); tv != nil {
			out[k] = tv
		}
	}
	return out
}

// serveValueToProto carries a node value or hint: a scalar as its
// TypedValue case, anything else as any_json. A value that does not
// marshal is dropped, as semantic.go documents for Semantics.Value.
func serveValueToProto(v any) *controlv1.TypedValue {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_StringValue{StringValue: wireText(x)}}
	case int:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_IntValue{IntValue: int64(x)}}
	case int64:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_IntValue{IntValue: x}}
	case bool:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_BoolValue{BoolValue: x}}
	case float64:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_FloatValue{FloatValue: x}}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return &controlv1.TypedValue{Kind: &controlv1.TypedValue_AnyJson{AnyJson: b}}
}

func opToServeProto(o serve.Op) *servev1.Op {
	out := &servev1.Op{Id: o.ID, Parent: o.Parent, Index: int32(o.Index), Node: nodeToServeProto(o.Node)}
	switch o.Op {
	case serve.OpInsert:
		out.Op = servev1.OpKind_OP_KIND_INSERT
	case serve.OpRemove:
		out.Op = servev1.OpKind_OP_KIND_REMOVE
	case serve.OpMove:
		out.Op = servev1.OpKind_OP_KIND_MOVE
	case serve.OpUpdate:
		out.Op = servev1.OpKind_OP_KIND_UPDATE
		out.Fields = fieldsToServeProto(o.Fields)
	}
	return out
}

// fieldsToServeProto reads an update op's Fields: only the keys present
// are set, each replacing its field whole.
func fieldsToServeProto(f map[string]any) *servev1.NodeFields {
	out := &servev1.NodeFields{}
	for k, v := range f {
		switch k {
		case "name":
			s, _ := v.(string)
			s = wireText(s)
			out.Name = &s
		case "value":
			out.Value = serveValueToProto(v)
			if out.Value == nil {
				out.Value = &controlv1.TypedValue{}
			}
		case "states":
			s, _ := v.(gooey.States)
			out.States = statesToServeProto(s)
		case "hints":
			h, _ := v.(map[string]any)
			out.Hints = &servev1.HintSet{Values: hintsToServeProto(h)}
		case "actions":
			a, _ := v.([]serve.Action)
			out.Actions = &servev1.ActionSet{Actions: actionsToServeProto(a)}
		case "style":
			s, _ := v.(string)
			out.Style = &s
		}
	}
	return out
}
