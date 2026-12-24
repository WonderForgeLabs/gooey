package grpc

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/WonderForgeLabs/gooey/serve"

	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

// tagText is what the tree's tag text says.
func tagText(n *servev1.Node) string {
	return nodeWhere(n, func(n *servev1.Node) bool { return strings.HasSuffix(n.Id, "/n:tag") }).GetName()
}

func getTree(t *testing.T, h *serveHarness, o opened) (*servev1.Node, int64) {
	t.Helper()
	r, err := o.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r.GetSnapshot().GetNode(), r.GetSnapshot().GetRevision()
}

func TestServeServerSetValuesReachesEveryOpenSessionAsADiff(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	a, b, other := h.open(t), h.open(t), h.openOn(t, "s2")
	for _, v := range []string{"one", "two"} {
		if err := h.srv.SetValues("s1", map[string]any{"Tag": v}); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []opened{a, b} {
		r, err := o.get(h, &o.snap.Revision)
		if err != nil {
			t.Fatal(err)
		}
		d := r.GetDiff()
		if d == nil || d.ToRevision != o.snap.Revision+2 {
			t.Fatalf("got %v, want a diff of two steps", r)
		}
		if got := tagText(applyProtoOps(t, o.snap.Node, d.Ops)); got != "two" {
			t.Errorf("the diff gives %q", got)
		}
	}
	if r, err := other.get(h, &other.snap.Revision); err != nil || len(r.GetDiff().GetOps()) != 0 || r.GetDiff() == nil {
		t.Errorf("another surface's session got %v, %v", r, err)
	}
	if err := h.srv.SetValues("nobody has it open", map[string]any{"X": 1}); err != nil {
		t.Errorf("a surface nobody has open: %v", err)
	}
}

func TestServeServerSetValuesReportsWhatASessionRefuses(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	if err := h.srv.SetValues("s1", map[string]any{"Tag": 7}); err == nil || !strings.Contains(err.Error(), `"Tag"`) {
		t.Errorf("error %v", err)
	}
	if _, rev := getTree(t, h, o); rev != o.snap.Revision {
		t.Errorf("a refused value moved the revision to %d", rev)
	}
}

// A command that changes the page is the ordinary case, and it runs inside
// the act. Its step is recorded before the act's own, and both reach the
// client.
func TestServeServerACommandMaySetValues(t *testing.T) {
	var h *serveHarness
	h = newServeHarness(t, func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		s, _, err := h.stored(id)
		s.Markup = []byte(strings.Replace(serveFormDoc, "{{nfc:Read `ntag` | into .Tag}}", "{{serve:Command `scan` .Who}}", 1))
		s.Markup = []byte(strings.Replace(string(s.Markup), ` xmlns:nfc="wonderforge.io/gooey/cap/nfc"`, "", 1))
		return s, serve.Config{OnCommand: func(string, string, []string) error {
			return h.srv.SetValues("s1", map[string]any{"Tag": "scanned"})
		}}, err
	}, nil)
	o := h.open(t)
	done := make(chan error, 1)
	var resp *servev1.ActResponse
	go func() {
		var err error
		resp, err = o.act(h, invokeAct(o.snap.Revision, nodeID(t, o.snap.Node, "scan")))
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the act and its command's SetValues wait for each other")
	}
	r, err := o.get(h, &o.snap.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if d := r.GetDiff(); d == nil || tagText(applyProtoOps(t, o.snap.Node, d.Ops)) != "scanned" {
		t.Errorf("after the act's %v, Get gives %v", resp, r)
	}
}

// The history is in revision order although the command's step is recorded
// first, here with an act that changes the tree itself.
func TestServeHistoryKeepsRevisionOrder(t *testing.T) {
	e := &serveEntry{answered: map[string]bool{}}
	step := func(rev int64) {
		e.record("s", serve.Result{Revision: rev, Ops: []serve.Op{{Op: serve.OpRemove, ID: "x"}}})
	}
	step(1)
	step(3)
	step(2)
	d, ok := e.since(0, 3)
	if !ok || d.ToRevision != 3 || len(d.Ops) != 3 {
		t.Errorf("since gives %v, %v", d, ok)
	}
}

// resolve reads the store, the host changes it, and only then is the
// session live. The session must still hold the change.
func TestServeServerSetValuesDuringAnOpenIsNotLost(t *testing.T) {
	var h *serveHarness
	h = newServeHarness(t, func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		s, c, err := h.stored(id)
		for _, v := range []string{"older", "newer"} {
			vals := map[string]any{"Tag": v}
			if err := h.srv.SetValues(id, vals); err != nil {
				t.Error(err)
			}
			vals["Tag"] = "changed after the call"
		}
		return s, c, err
	}, nil)
	if got := tagText(h.open(t).snap.Node); got != "newer" {
		t.Errorf("the new session shows %q", got)
	}
	if n := len(h.srv.opening); n != 0 {
		t.Errorf("%d openings are kept", n)
	}
}

// A value the surface does not take costs the client nothing, opening or
// open, and does not take the good ones with it.
func TestServeServerARefusedValueDuringAnOpenIsDropped(t *testing.T) {
	var h *serveHarness
	h = newServeHarness(t, func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		for _, vals := range []map[string]any{
			{"Tag": "new"},
			{"Who": "ann"},
			{"Tag": 7},
			{"Who": 7},
			{"Tag": "half", "Nope": "x"},
		} {
			if err := h.srv.SetValues(id, vals); err != nil {
				t.Error(err)
			}
		}
		return h.stored(id)
	}, nil)
	o := h.open(t)
	if got := tagText(o.snap.Node); got != "new" {
		t.Errorf("the new session shows %q", got)
	}
	if got := fieldNode(o.snap.Node).GetValue().GetStringValue(); got != "ann" {
		t.Errorf("the field holds %q", got)
	}
}

// However many calls come while a surface resolves, only the last of each
// kind is kept, in the order of the calls.
func TestServeOpeningKeepsTheLastCallOfEachKind(t *testing.T) {
	var o serveOpening
	for i := range 1000 {
		o.keep(map[string]any{"Tag": "a", "N": i})
		o.keep(map[string]any{"Tag": "b"})
		o.keep(map[string]any{"Tag": i})
	}
	o.keep(map[string]any{"Tag": "last", "N": 0})
	if len(o.sets) != 3 {
		t.Fatalf("%d calls are kept", len(o.sets))
	}
	if got := o.sets[0].values["Tag"]; got != "b" {
		t.Errorf("the first kept call sets %v", got)
	}
	if got := o.sets[2].values["Tag"]; got != "last" {
		t.Errorf("the last kept call sets %v", got)
	}
}

func TestServeServerAFailedOpenIsForgotten(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "nope", Hello: serveHello()})
	mustCode(t, err, codes.NotFound)
	if n := len(h.srv.opening); n != 0 {
		t.Errorf("%d openings are kept", n)
	}
}

func TestServeServerSetValuesDoesNotKeepASessionAlive(t *testing.T) {
	clock := &testClock{t: time.Unix(0, 0)}
	h := newServeHarness(t, nil, nil, WithSessionTTL(time.Minute), withClock(clock.now))
	o := h.open(t)
	for range 3 {
		clock.advance(30 * time.Second)
		if err := h.srv.SetValues("s1", map[string]any{"Tag": clock.now().String()}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := o.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
}

// Acts, questions, opens and the host's changes at once: each client that
// follows the diffs ends with the server's tree.
func TestServeServerSetValuesWhileClientsAct(t *testing.T) {
	var h *serveHarness
	var opens sync.Mutex // the harness counts its opens
	h = newServeHarness(t, func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		opens.Lock()
		defer opens.Unlock()
		return h.stored(id)
	}, nil)
	stop := make(chan struct{})
	var host, clients sync.WaitGroup
	checks := make(chan func(), 4)
	host.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if err := h.srv.SetValues("s1", map[string]any{"Tag": time.Duration(i).String()}); err != nil {
					t.Error(err)
					return
				}
			}
		}
	})
	for range 4 {
		clients.Go(func() {
			r, err := h.srv.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello("nfc")})
			if err != nil {
				t.Error(err)
				return
			}
			o := opened{r.SessionId, r.Snapshot}
			tree, rev := o.snap.Node, o.snap.Revision
			take := func(d *servev1.Diff, s *servev1.Snapshot) {
				switch {
				case s != nil:
					tree, rev = s.Node, s.Revision
				case d.FromRevision == rev:
					tree, rev = applyProtoOps(t, tree, d.Ops), d.ToRevision
				}
			}
			for i := range 40 {
				a, err := o.act(h, setValueAct(rev, "r/n:who", strings.Repeat("x", i%5)))
				if err != nil {
					t.Error(err)
					return
				}
				take(a.GetDiff(), a.GetStaleSnapshot())
				g, err := o.get(h, &rev)
				if err != nil {
					t.Error(err)
					return
				}
				take(g.GetDiff(), g.GetSnapshot())
			}
			checks <- func() {
				g, err := o.get(h, &rev)
				if err != nil {
					t.Error(err)
					return
				}
				take(g.GetDiff(), g.GetSnapshot())
				want, at := getTree(t, h, o)
				if rev != at || tagText(tree) != tagText(want) {
					t.Errorf("the client is at %d and shows %q, the server is at %d with %q", rev, tagText(tree), at, tagText(want))
				}
			}
		})
	}
	clients.Wait()
	close(stop)
	host.Wait()
	close(checks)
	for check := range checks {
		check()
	}
}
