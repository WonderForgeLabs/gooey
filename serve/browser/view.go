// Package browser serves gooey surfaces to the web page that the program
// itself runs in. The program is compiled for GOOS=js GOARCH=wasm, and
// clients/web/gooey-react loads it (wasmTransport) and draws what it
// serves. There is no server: the engine, the markup and the values are in
// the page, and an act is a function call.
//
//	func main() {
//		browser.Serve(func(ctx context.Context, v *browser.View) (serve.Surface, serve.Config, error) {
//			go watch(ctx, v) // calls v.SetValues as readings change
//			return serve.Surface{ID: v.Surface, Kind: serve.KindPage, Markup: page, Values: first},
//				serve.Config{OnCommand: command}, nil
//		})
//	}
//
// The page, its role set and its renderer are those of a page served from a
// host (package serve, grpc/web), so a surface can move from one to the
// other with no change to its markup. What differs is who is trusted.
// Everything here is in the visitor's hands: their browser holds the
// program, its values and its commands. A program here has the visitor's
// own rights and no others, so anything that decides what they may do stays
// on a server that checks.
//
// The page can also change an open view, as gooey.control.v1 changes an app:
// see control.go, and wasmTransport's control.
//
// Decision record: docs/specs/2026-12-25-serve-in-the-page.md.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"sync"

	"github.com/WonderForgeLabs/gooey/serve"
)

// Open says what a view shows. It runs once for each view the page opens,
// on a goroutine of its own, so it may wait for an answer from the network.
//
// ctx ends when the page closes the view. A goroutine that Open starts for
// the view ends with it.
//
// An error is written to the browser's console, and the page says that it
// could not be opened.
type Open func(ctx context.Context, v *View) (serve.Surface, serve.Config, error)

// View is one open surface on the page.
type View struct {
	// Surface is the id the page asked for.
	Surface string

	hello  serve.Hello
	send   func([]byte)
	log    io.Writer
	ctx    context.Context
	cancel context.CancelFunc

	// actMu guards the acts that wait. wake holds one signal that there are
	// some.
	actMu sync.Mutex
	acts  []serve.Act
	wake  chan struct{}

	// mu guards the rest, and is held across a send, so that the page gets
	// its trees in revision order. It is never held while a command runs, as
	// a command may call SetValues.
	mu      sync.Mutex
	surface serve.Surface
	sess    *serve.Session
	early   []map[string]any
	sent    *serve.Node
	rev     int64
	asked   map[string]bool
	ended   bool
}

// message is what the page is sent: one field is set.
type message struct {
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	Diff     json.RawMessage `json:"diff,omitempty"`
	// Refused is what the person has to know about their last act.
	Refused string `json:"refused,omitempty"`
	// Ended is why the view is over.
	Ended string `json:"ended,omitempty"`
}

const (
	notOpened = "This page could not be opened."
	stopped   = "This page stopped working."
	failed    = "That did not work."
	stale     = "The page changed before that arrived. Look again, and try once more."
)

// newView starts a view of surface id for the client that sent hello. send
// gets each message, one at a time, and must not call the view.
func newView(open Open, id string, hello serve.Hello, send func([]byte)) *View {
	ctx, cancel := context.WithCancel(context.Background())
	v := &View{
		Surface: id, hello: hello, send: send, log: os.Stderr, ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), asked: map[string]bool{},
	}
	go v.run(open)
	return v
}

// SetValues changes the surface's values, such as readings that the program
// has just fetched, and shows them. vals holds the ones that change, as
// serve.Session.SetValues says, and an error is one of those it names.
//
// Before the surface is open, in Open itself say, there is nothing to check
// vals against. They wait, the error is nil, and they are set as the surface
// opens. Those that it then refuses are left out, and the browser's console
// says so. After the view is closed SetValues does nothing.
//
// It is safe from any goroutine, serve.Config.OnCommand's included.
func (v *View) SetValues(vals map[string]any) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ended || v.ctx.Err() != nil {
		return nil
	}
	if v.sess == nil {
		v.early = append(v.early, maps.Clone(vals))
		return nil
	}
	if _, err := v.sess.SetValues(vals); err != nil {
		if errors.Is(err, serve.ErrClosed) {
			v.end(stopped)
		}
		return err
	}
	v.show()
	return nil
}

// act takes one act of the page. Acts run in order. Of a field's texts that
// wait one after the other, only the newest matters.
func (v *View) act(a serve.Act) {
	v.actMu.Lock()
	if n := len(v.acts); n > 0 && a.SetValue != nil && v.acts[n-1].SetValue != nil && v.acts[n-1].NodeID == a.NodeID {
		v.acts = v.acts[:n-1]
	}
	v.acts = append(v.acts, a)
	v.actMu.Unlock()
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *View) next() (serve.Act, bool) {
	v.actMu.Lock()
	defer v.actMu.Unlock()
	if len(v.acts) == 0 {
		return serve.Act{}, false
	}
	a := v.acts[0]
	v.acts = v.acts[1:]
	return a, true
}

// again sends the whole tree once more, for a page that could not use a
// diff. It does not wait, because the page may ask while it is sent one.
func (v *View) again() {
	go func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.sess != nil && !v.ended {
			v.whole()
		}
	}()
}

// close ends the view. Nothing is sent after it.
func (v *View) close() { v.cancel() }

func (v *View) run(open Open) {
	defer v.cancel()
	sess, err := v.start(open)
	if sess != nil {
		defer sess.Close()
	}
	if err != nil {
		fmt.Fprintf(v.log, "gooey: surface %q: %v\n", v.Surface, err)
		v.mu.Lock()
		v.end(notOpened)
		v.mu.Unlock()
		return
	}
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-v.wake:
		}
		for a, ok := v.next(); ok && v.ctx.Err() == nil; a, ok = v.next() {
			if !v.apply(sess, a) {
				return
			}
		}
	}
}

func (v *View) start(open Open) (*serve.Session, error) {
	surface, cfg, err := open(v.ctx, v)
	if err != nil {
		return nil, err
	}
	if surface.ID == "" {
		surface.ID = v.Surface
	}
	sess, err := serve.Open(surface, v.hello, cfg)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, vals := range v.early {
		if _, err := sess.SetValues(vals); err != nil {
			fmt.Fprintf(v.log, "gooey: surface %q: values set before it opened: %v\n", v.Surface, err)
		}
	}
	v.surface, v.sess, v.early = surface, sess, nil
	v.whole()
	return sess, nil
}

// apply runs one act and shows what it did. It returns false when the
// session is over.
func (v *View) apply(sess *serve.Session, a serve.Act) bool {
	if a.SurfaceID == "" {
		a.SurfaceID = v.surface.ID // the page has one surface to each view
	}
	_, err := sess.Apply(a)
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case err == nil:
		v.show()
	case errors.Is(err, serve.ErrClosed):
		v.end(stopped)
		return false
	case errors.Is(err, serve.ErrStale):
		v.post(message{Refused: stale})
		v.whole()
	case errors.Is(err, serve.ErrRefused):
		// The whole tree, so that a field shows what the session holds and
		// not the text that it refused.
		v.post(message{Refused: "That was refused: " + err.Error()})
		v.whole()
	default:
		// The act ran, but its command did not work, or its request is
		// answered already.
		fmt.Fprintf(v.log, "gooey: surface %q: %v\n", v.Surface, err)
		v.show()
		v.post(message{Refused: failed})
	}
	return !v.ended
}

// show sends what changed since the tree the page has. It compares the two
// trees, and does not pass on the ops of an act or of a SetValues, because
// those two can end in the other order than they ran. The caller holds mu.
func (v *View) show() {
	n, rev := v.sess.Snapshot()
	if n == nil {
		v.end(stopped)
		return
	}
	made := v.unasked()
	if rev == v.rev && len(made) == 0 {
		return
	}
	b, err := EncodeDiff(v.surface.ID, v.rev, rev, serve.Diff(v.sent, n), made)
	if err != nil {
		v.broken(err)
		return
	}
	v.sent, v.rev = n, rev
	v.post(message{Diff: b})
}

// whole sends the whole tree. The caller holds mu.
func (v *View) whole() {
	n, rev := v.sess.Snapshot()
	if n == nil {
		v.end(stopped)
		return
	}
	v.unasked()
	b, err := EncodeSnapshot(v.surface, n, rev, v.sess.Pending())
	if err != nil {
		v.broken(err)
		return
	}
	v.sent, v.rev = n, rev
	v.post(message{Snapshot: b})
}

// unasked returns the capability requests that the page was not sent yet,
// and counts them as sent.
func (v *View) unasked() []serve.CapabilityRequest {
	var out []serve.CapabilityRequest
	for _, r := range v.sess.Pending() {
		if !v.asked[r.RequestID] {
			v.asked[r.RequestID] = true
			out = append(out, r)
		}
	}
	return out
}

func (v *View) broken(err error) {
	fmt.Fprintf(v.log, "gooey: surface %q: %v\n", v.Surface, err)
	v.end(stopped)
}

// end tells the page that the view is over, once. The caller holds mu.
func (v *View) end(why string) {
	v.post(message{Ended: why})
	v.ended = true
	v.cancel()
}

// post sends m, unless the view is over. The caller holds mu.
func (v *View) post(m message) {
	if v.ended || v.ctx.Err() != nil {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err) // strings, and JSON that this package has just written
	}
	v.send(b)
}
