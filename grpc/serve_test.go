package grpc

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	grpcgo "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	"github.com/WonderForgeLabs/gooey/serve"

	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

const serveFormDoc = `<Gooey xmlns:serve="wonderforge.io/gooey/serve" xmlns:nfc="wonderforge.io/gooey/cap/nfc"><VStack>
  <TextBox Name="who" Text="{{.Who}}"/>
  <Text Name="echo">{{.Who}}</Text>
  <Checkbox Name="show" Label="show" Checked="{{.Show}}"/>
  <TextBox Name="extra" Text="{{.Extra}}" Visibility="{{.Show}}"/>
  <Button Name="go" Content="go" Click="{{serve:Command ` + "`approve`" + ` ` + "`now`" + `}}"/>
  <Button Name="scan" Content="scan" Click="{{nfc:Read ` + "`ntag`" + ` | into .Tag}}"/>
  <Text Name="tag">{{.Tag}}</Text>
</VStack></Gooey>`

func serveValues() map[string]any {
	return map[string]any{"Who": "", "Tag": "", "Show": true, "Extra": ""}
}

type hostCall struct {
	surface, name string
	args          []string
}

// serveHarness is a ServeServer behind a bufconn listener.
type serveHarness struct {
	srv    *ServeServer
	client servev1.ServeServiceClient
	calls  []hostCall
	opens  int
}

func (h *serveHarness) stored(id string) (serve.Surface, serve.Config, error) {
	if id != "s1" && id != "s2" {
		return serve.Surface{}, serve.Config{}, ErrSurfaceNotFound
	}
	h.opens++
	surface := serve.Surface{
		ID: id, Kind: serve.KindPage, Version: 2, Revision: 5,
		Markup: []byte(serveFormDoc), Values: serveValues(),
	}
	cfg := serve.Config{OnCommand: func(surfaceID, name string, args []string) error {
		h.calls = append(h.calls, hostCall{surfaceID, name, args})
		return nil
	}}
	return surface, cfg, nil
}

func allowAll(context.Context, string) error { return nil }

func newServeHarness(t *testing.T, resolve func(context.Context, string) (serve.Surface, serve.Config, error), authorize func(context.Context, string) error, opts ...ServeOption) *serveHarness {
	t.Helper()
	h := &serveHarness{}
	if resolve == nil {
		resolve = func(_ context.Context, id string) (serve.Surface, serve.Config, error) { return h.stored(id) }
	}
	if authorize == nil {
		authorize = allowAll
	}
	h.srv = NewServeServer(resolve, authorize, opts...)
	lis := bufconn.Listen(1 << 20)
	gs := grpcgo.NewServer()
	servev1.RegisterServeServiceServer(gs, h.srv)
	go gs.Serve(lis)
	conn, err := grpcgo.NewClient("passthrough:///bufnet",
		grpcgo.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpcgo.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		gs.Stop()
		h.srv.Close()
	})
	h.client = servev1.NewServeServiceClient(conn)
	return h
}

func serveHello(caps ...string) *servev1.Hello {
	return &servev1.Hello{Client: "test", RoleSetVersion: serve.RoleSetVersion, Capabilities: caps}
}

// opened is one client's session.
type opened struct {
	id   string
	snap *servev1.Snapshot
}

// open opens s1 for a client that can run the nfc capability, which the
// test document declares.
func (h *serveHarness) open(t *testing.T) opened { return h.openOn(t, "s1") }

func (h *serveHarness) openOn(t *testing.T, surface string) opened {
	t.Helper()
	resp, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: surface, Hello: serveHello("nfc")})
	if err != nil {
		t.Fatalf("Open %s: %v", surface, err)
	}
	if resp.SessionId == "" {
		t.Fatal("Open returned no session id")
	}
	return opened{resp.SessionId, resp.Snapshot}
}

func (o opened) act(h *serveHarness, a *servev1.Act) (*servev1.ActResponse, error) {
	return h.client.Act(context.Background(), &servev1.ActRequest{SessionId: o.id, Act: a})
}

func (o opened) get(h *serveHarness, since *int64) (*servev1.GetResponse, error) {
	return h.client.Get(context.Background(), &servev1.GetRequest{SessionId: o.id, SinceRevision: since})
}

func nodeWhere(n *servev1.Node, f func(*servev1.Node) bool) *servev1.Node {
	if n == nil {
		return nil
	}
	if f(n) {
		return n
	}
	for _, c := range n.Children {
		if x := nodeWhere(c, f); x != nil {
			return x
		}
	}
	return nil
}

// fieldNode is the first TextBox's node: the first of role "field".
func fieldNode(n *servev1.Node) *servev1.Node {
	return nodeWhere(n, func(x *servev1.Node) bool { return x.Role == "field" })
}

func nodeID(t *testing.T, n *servev1.Node, name string) string {
	t.Helper()
	x := nodeWhere(n, func(x *servev1.Node) bool { return x.Id == "r/n:"+name })
	if x == nil {
		t.Fatalf("no node named %q in %v", name, n)
	}
	return x.Id
}

func buttonNamed(n *servev1.Node, name string) *servev1.Node {
	return nodeWhere(n, func(x *servev1.Node) bool { return x.Role == "button" && x.Name == name })
}

func setValueAct(rev int64, node, v string) *servev1.Act {
	return &servev1.Act{RevisionSeen: rev, NodeId: node, Action: &servev1.Act_SetValue{SetValue: v}}
}

func invokeAct(rev int64, node string) *servev1.Act {
	return &servev1.Act{RevisionSeen: rev, NodeId: node, Action: &servev1.Act_Invoke{Invoke: "Click"}}
}

func mustCode(t *testing.T, err error, want codes.Code) *status.Status {
	t.Helper()
	st, ok := status.FromError(err)
	if !ok || st.Code() != want {
		t.Fatalf("error = %v, want code %v", err, want)
	}
	return st
}

// applyProtoOps is the reference client: it applies ops to a copy of a
// tree, as docs/specs/2026-12-19-serve-contract.md describes them.
func applyProtoOps(t *testing.T, tree *servev1.Node, ops []*servev1.Op) *servev1.Node {
	t.Helper()
	root := proto.Clone(tree).(*servev1.Node)
	var find func(n *servev1.Node, id string) (parent *servev1.Node, i int, node *servev1.Node)
	find = func(n *servev1.Node, id string) (*servev1.Node, int, *servev1.Node) {
		if n.Id == id {
			return nil, 0, n
		}
		for i, c := range n.Children {
			if c.Id == id {
				return n, i, c
			}
			if p, j, x := find(c, id); x != nil {
				return p, j, x
			}
		}
		return nil, 0, nil
	}
	detach := func(id string) *servev1.Node {
		p, i, x := find(root, id)
		if x == nil || p == nil {
			t.Fatalf("op on %q: no such node or the root", id)
		}
		p.Children = append(p.Children[:i], p.Children[i+1:]...)
		return x
	}
	attach := func(parent string, index int, n *servev1.Node) {
		_, _, p := find(root, parent)
		if p == nil || index > len(p.Children) {
			t.Fatalf("op into %q at %d: no such parent or index", parent, index)
		}
		p.Children = append(p.Children, nil)
		copy(p.Children[index+1:], p.Children[index:])
		p.Children[index] = n
	}
	for _, o := range ops {
		switch o.Op {
		case servev1.OpKind_OP_KIND_INSERT:
			if o.Parent == "" {
				root = proto.Clone(o.Node).(*servev1.Node)
			} else {
				attach(o.Parent, int(o.Index), proto.Clone(o.Node).(*servev1.Node))
			}
		case servev1.OpKind_OP_KIND_REMOVE:
			detach(o.Id)
		case servev1.OpKind_OP_KIND_MOVE:
			attach(o.Parent, int(o.Index), detach(o.Id))
		case servev1.OpKind_OP_KIND_UPDATE:
			_, _, n := find(root, o.Id)
			if n == nil {
				t.Fatalf("update of %q: no such node", o.Id)
			}
			f := o.Fields
			if f.Name != nil {
				n.Name = *f.Name
			}
			if f.Value != nil {
				n.Value = f.Value
				if f.Value.Kind == nil {
					n.Value = nil
				}
			}
			if f.States != nil {
				n.States = f.States
			}
			if f.Hints != nil {
				n.Hints = f.Hints.Values
			}
			if f.Actions != nil {
				n.Actions = f.Actions.Actions
			}
			if f.Style != nil {
				n.Style = *f.Style
			}
		default:
			t.Fatalf("unknown op %v", o.Op)
		}
	}
	return root
}

func TestServeServerRoundTrip(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	snap := o.snap
	if snap.GetSurface().GetId() != "s1" || snap.GetSurface().GetKind() != "page" || snap.GetSurface().GetVersion() != 2 {
		t.Errorf("surface = %v", snap.GetSurface())
	}
	if snap.Revision != 5 {
		t.Errorf("revision = %d, want the stored surface's 5", snap.Revision)
	}
	field := fieldNode(snap.Node)
	if field == nil || len(field.Actions) == 0 || field.Actions[0].Kind != "set" {
		t.Fatalf("no field node with a set action in %v", snap.Node)
	}

	resp, err := o.act(h, setValueAct(snap.Revision, field.Id, "hello"))
	if err != nil {
		t.Fatalf("Act: %v", err)
	}
	diff := resp.GetDiff()
	if diff == nil {
		t.Fatalf("Act answered %v, want a diff", resp)
	}
	if diff.SurfaceId != "s1" || diff.FromRevision != snap.Revision || diff.ToRevision != snap.Revision+1 || len(diff.Ops) == 0 {
		t.Errorf("diff = %v", diff)
	}

	got, err := o.get(h, proto.Int64(snap.Revision))
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !proto.Equal(got.GetDiff(), diff) {
		t.Errorf("Get since %d = %v, want the diff Act returned: %v", snap.Revision, got, diff)
	}

	// Nothing changed since the current revision: an empty diff.
	now, err := o.get(h, proto.Int64(diff.ToRevision))
	if err != nil {
		t.Fatal(err)
	}
	if d := now.GetDiff(); d == nil || len(d.Ops) != 0 || d.FromRevision != d.ToRevision {
		t.Errorf("Get at the current revision = %v, want an empty diff", now)
	}
}

// WithOnChange hears of each act that moved the revision, with the
// session's values after it and the new revision, and the hook can call
// Get. An act that
// changes nothing, and a refused act, call it not at all.
func TestServeServerOnChangeGetsTheValuesOfEachRevision(t *testing.T) {
	type change struct {
		surface  string
		values   map[string]any
		revision int64
	}
	var (
		changes []change
		h       *serveHarness
		session string
	)
	h = newServeHarness(t, nil, nil, WithOnChange(func(ctx context.Context, surfaceID string, values map[string]any, revision int64) {
		changes = append(changes, change{surfaceID, values, revision})
		if _, err := h.srv.Get(ctx, &servev1.GetRequest{SessionId: session}); err != nil {
			t.Errorf("the hook could not call the server back: %v", err)
		}
	}))
	o := h.open(t)
	session = o.id
	who := nodeID(t, o.snap.Node, "who")

	resp, err := o.act(h, setValueAct(o.snap.Revision, who, "ann"))
	if err != nil {
		t.Fatal(err)
	}
	rev := resp.GetDiff().GetToRevision()
	if len(changes) != 1 {
		t.Fatalf("the hook ran %d times for one act that moved the revision, want once", len(changes))
	}
	c := changes[0]
	if c.surface != "s1" || c.revision != rev || c.values["Who"] != "ann" || c.values["Show"] != true {
		t.Errorf("hook got %+v, want s1 at revision %d with Who ann and the other values kept", c, rev)
	}

	if _, err := o.act(h, setValueAct(rev, who, "ann")); err != nil {
		t.Fatal(err)
	}
	if _, err := o.act(h, setValueAct(rev, nodeID(t, o.snap.Node, "echo"), "x")); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("a set on a text gave %v, want INVALID_ARGUMENT", err)
	}
	if len(changes) != 1 {
		t.Errorf("the hook ran for an act that moved no revision: %+v", changes[1:])
	}
}

// waitCtx tells when a call starts to wait on its context.
type waitCtx struct {
	context.Context
	waiting func()
}

func (c waitCtx) Done() <-chan struct{} {
	c.waiting()
	return c.Context.Done()
}

// Two acts race on one session, and the first one's hook is slow. The
// second act must wait for it, or a host that stores each hook call ends
// with the older values. While it waits, a Get still answers, because the
// hook may call it, and an act whose context ends leaves without a change
// (#615).
func TestServeServerOnChangeCallsComeInRevisionOrder(t *testing.T) {
	type call struct {
		who      any
		revision int64
	}
	calls, release := make(chan call, 3), make(chan struct{})
	h := newServeHarness(t, nil, nil, WithOnChange(func(_ context.Context, _ string, values map[string]any, revision int64) {
		calls <- call{values["Who"], revision}
		<-release
	}))
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	o := h.open(t)
	who := nodeID(t, o.snap.Node, "who")
	base, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// act runs on the server directly, so that the server sees waitCtx.
	act := func(ctx context.Context, v string) (waiting chan struct{}, done chan error) {
		waiting, done = make(chan struct{}), make(chan error, 1)
		wctx := waitCtx{ctx, sync.OnceFunc(func() { close(waiting) })}
		go func() {
			_, err := h.srv.Act(wctx, &servev1.ActRequest{SessionId: o.id, Act: setValueAct(o.snap.Revision, who, v)})
			done <- err
		}()
		return waiting, done
	}
	mustWait := func(waiting chan struct{}) {
		t.Helper()
		select {
		case <-waiting:
		case c := <-calls:
			t.Fatalf("the hook ran for %+v while an earlier call had not returned", c)
		case <-base.Done():
			t.Fatal("the act does not wait on its context while an earlier hook runs")
		}
	}

	_, annDone := act(base, "ann")
	ann := <-calls

	goneCtx, giveUp := context.WithCancel(base)
	waiting, goneDone := act(goneCtx, "gone")
	mustWait(waiting)
	giveUp()
	select {
	case err := <-goneDone:
		if status.Code(err) != codes.Canceled {
			t.Errorf("an act whose client left while it waited gave %v, want CANCELLED", err)
		}
	case <-base.Done():
		t.Fatal("an act whose client left still waits for the hook")
	}

	waiting, bobDone := act(base, "bob")
	mustWait(waiting)
	getCtx, cancelGet := context.WithTimeout(base, 5*time.Second)
	defer cancelGet()
	if _, err := h.client.Get(getCtx, &servev1.GetRequest{SessionId: o.id}); err != nil {
		t.Fatalf("a Get while a hook runs and an act waits: %v", err)
	}

	unblock()
	for _, done := range []chan error{annDone, bobDone} {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if bob, want := <-calls, (call{"bob", ann.revision + 1}); ann.who != "ann" || bob != want {
		t.Errorf("the hook heard %+v then %+v, want ann then %+v", ann, bob, want)
	}
}

func TestServeServerStaleActIsAnAnswerNotAnError(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	show, extra := nodeID(t, o.snap.Node, "show"), nodeID(t, o.snap.Node, "extra")

	// One act removes the extra field; an act on it after that is stale.
	if _, err := o.act(h, setValueAct(o.snap.Revision, show, "false")); err != nil {
		t.Fatal(err)
	}
	cur, err := o.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	if nodeWhere(cur.GetSnapshot().Node, func(n *servev1.Node) bool { return n.Id == extra }) != nil {
		t.Fatal("the extra field is still in the tree")
	}
	resp, err := o.act(h, setValueAct(o.snap.Revision, extra, "x"))
	if err != nil {
		t.Fatalf("a stale act is an answer, got error %v", err)
	}
	stale := resp.GetStaleSnapshot()
	if stale == nil {
		t.Fatalf("Act answered %v, want stale_snapshot", resp)
	}
	if !proto.Equal(stale, cur.GetSnapshot()) {
		t.Errorf("stale snapshot = %v, want the current one %v", stale, cur.GetSnapshot())
	}
}

func TestServeServerGetFallsBackToSnapshot(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	for name, since := range map[string]*int64{
		"nothing held":     nil,
		"unknown revision": proto.Int64(o.snap.Revision - 3),
		"future revision":  proto.Int64(o.snap.Revision + 9),
	} {
		got, err := o.get(h, since)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.GetSnapshot() == nil || !proto.Equal(got.GetSnapshot().Node, o.snap.Node) || got.GetSnapshot().Revision != o.snap.Revision {
			t.Errorf("%s: Get = %v, want the snapshot", name, got)
		}
	}
}

func TestServeServerGetCatchesUpAcrossActs(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	field := fieldNode(o.snap.Node)
	last := &servev1.Diff{ToRevision: o.snap.Revision}
	for _, v := range []string{"a", "ab", "abc"} {
		r, err := o.act(h, setValueAct(last.ToRevision, field.Id, v))
		if err != nil {
			t.Fatal(err)
		}
		last = r.GetDiff()
	}
	got, err := o.get(h, proto.Int64(o.snap.Revision))
	if err != nil {
		t.Fatal(err)
	}
	d := got.GetDiff()
	if d == nil || d.FromRevision != o.snap.Revision || d.ToRevision != last.ToRevision {
		t.Fatalf("Get across three acts = %v", got)
	}
	fresh, err := o.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	mirrored := applyProtoOps(t, o.snap.Node, d.Ops)
	if !proto.Equal(mirrored, fresh.GetSnapshot().Node) {
		t.Errorf("the joined ops give %v, a fresh snapshot is %v", mirrored, fresh.GetSnapshot().Node)
	}
}

func TestServeServerOpenRefusals(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	open := func(id string, hello *servev1.Hello) error {
		_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: id, Hello: hello})
		return err
	}
	mustCode(t, open("nope", serveHello()), codes.NotFound)
	mustCode(t, open("s1", nil), codes.InvalidArgument)

	old := serveHello("nfc")
	old.RoleSetVersion = serve.RoleSetVersion - 1
	st := mustCode(t, open("s1", old), codes.InvalidArgument)
	if !strings.Contains(st.Message(), "role set") {
		t.Errorf("message %q does not name the role set", st.Message())
	}

	// A capability the hello does not list is a namespace the session
	// does not grant.
	st = mustCode(t, open("s1", serveHello()), codes.InvalidArgument)
	if !strings.Contains(st.Message(), "nfc") {
		t.Errorf("message %q does not name the refused namespace", st.Message())
	}

	bad := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{ID: "s1", Kind: serve.KindPage, Markup: []byte(`<Gooey><Canvas/></Gooey>`)}, serve.Config{}, nil
	}, nil)
	_, err := bad.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
	st = mustCode(t, err, codes.Internal)
	if strings.Contains(st.Message(), "Canvas") || strings.Contains(st.Message(), "role set") {
		t.Errorf("message %q shows the host's markup to the client", st.Message())
	}
}

func TestServeServerOpenHidesHostErrors(t *testing.T) {
	cases := map[string]func(context.Context, string) (serve.Surface, serve.Config, error){
		"resolve": func(context.Context, string) (serve.Surface, serve.Config, error) {
			return serve.Surface{}, serve.Config{}, errors.New("dial tcp 10.0.0.9:5432: password authentication failed")
		},
		// The stored markup binds a value the surface does not hold: a
		// build failure of the host's own data.
		"build": func(context.Context, string) (serve.Surface, serve.Config, error) {
			return serve.Surface{ID: "s1", Kind: serve.KindPage, Markup: []byte(`<Text>{{.HostSecretColumn}}</Text>`)}, serve.Config{}, nil
		},
		// Markup the role set refuses is the host's fault, whatever it names.
		"validate": func(context.Context, string) (serve.Surface, serve.Config, error) {
			return serve.Surface{ID: "s1", Kind: serve.KindPage, Markup: []byte(`<Gooey><Image Name="vault" Src="/etc/secret.png"/></Gooey>`)}, serve.Config{}, nil
		},
		"other id": func(context.Context, string) (serve.Surface, serve.Config, error) {
			return serve.Surface{ID: "internal-7", Kind: serve.KindPage, Markup: []byte(`<Text>a</Text>`)}, serve.Config{}, nil
		},
	}
	for name, resolve := range cases {
		h := newServeHarness(t, resolve, nil)
		_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
		st := mustCode(t, err, codes.Internal)
		for _, leak := range []string{"10.0.0.9", "password", "HostSecretColumn", "internal-7", "secret.png", "vault", "serve:", "markup:"} {
			if strings.Contains(st.Message(), leak) {
				t.Errorf("%s: message %q leaks %q", name, st.Message(), leak)
			}
		}
	}
}

func TestServeServerRefusesAnActWithNoKind(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	_, err := o.act(h, &servev1.Act{RevisionSeen: o.snap.Revision, NodeId: "r"})
	mustCode(t, err, codes.InvalidArgument)
	_, err = o.act(h, &servev1.Act{SurfaceId: "other", NodeId: "r", Action: &servev1.Act_Invoke{Invoke: "Click"}})
	mustCode(t, err, codes.InvalidArgument)
}

func TestServeServerMapsRefusedActsToInvalidArgument(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	show, echo := nodeID(t, o.snap.Node, "show"), nodeID(t, o.snap.Node, "echo")

	// A value that does not parse, and a node that takes none.
	_, err := o.act(h, setValueAct(o.snap.Revision, show, "maybe"))
	mustCode(t, err, codes.InvalidArgument)
	_, err = o.act(h, setValueAct(o.snap.Revision, echo, "x"))
	mustCode(t, err, codes.InvalidArgument)
}

func TestServeServerSessionIDsGateGetAndAct(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	stranger := opened{id: "AAAAAAAAAAAAAAAAAAAAAA"}
	_, err := stranger.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
	_, err = stranger.act(h, setValueAct(0, "r", "x"))
	mustCode(t, err, codes.FailedPrecondition)
	_, err = (opened{}).get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
	if _, err := o.get(h, nil); err != nil {
		t.Errorf("the owner's session was affected: %v", err)
	}
}

func TestServeServerCommandFlowsToTheHost(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	btn := buttonNamed(o.snap.Node, "go")
	if btn == nil {
		t.Fatalf("no go button in %v", o.snap.Node)
	}
	if _, err := o.act(h, invokeAct(o.snap.Revision, btn.Id)); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 1 || h.calls[0].name != "approve" || h.calls[0].surface != "s1" {
		t.Errorf("host calls = %v", h.calls)
	}
}

func TestServeServerHidesHostCommandErrors(t *testing.T) {
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{ID: "s1", Kind: serve.KindPage, Markup: []byte(serveFormDoc), Values: serveValues()},
			serve.Config{OnCommand: func(string, string, []string) error {
				return errors.New("host secret: db password rejected")
			}}, nil
	}, nil)
	o := h.open(t)
	_, err := o.act(h, invokeAct(o.snap.Revision, buttonNamed(o.snap.Node, "go").Id))
	st := mustCode(t, err, codes.Internal)
	if strings.Contains(st.Message(), "secret") || strings.Contains(st.Message(), "password") {
		t.Errorf("message %q leaks the host's error", st.Message())
	}
}

func TestServeServerCapabilityFlow(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	btn := buttonNamed(o.snap.Node, "scan")
	resp, err := o.act(h, invokeAct(o.snap.Revision, btn.Id))
	if err != nil {
		t.Fatal(err)
	}
	reqs := resp.GetDiff().GetRequests()
	if len(reqs) != 1 || reqs[0].Capability != "nfc" || reqs[0].Fn != "Read" || reqs[0].NodeId != btn.Id ||
		len(reqs[0].Args) != 1 || reqs[0].Args[0] != "ntag" {
		t.Fatalf("requests = %v", reqs)
	}
	rev := resp.GetDiff().ToRevision

	// A client that missed the response gets the request from Get.
	got, err := o.get(h, proto.Int64(o.snap.Revision))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetDiff().GetRequests()) != 1 {
		t.Errorf("Get since %d lost the request: %v", o.snap.Revision, got)
	}

	answer := &servev1.Act{RevisionSeen: rev,
		Action: &servev1.Act_CapabilityResult{CapabilityResult: &servev1.CapabilityResult{RequestId: reqs[0].RequestId, Value: "04:AB"}}}
	done, err := o.act(h, answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(done.GetDiff().Ops) == 0 {
		t.Errorf("the result changed no node: %v", done)
	}

	// The request is answered once; a second answer is NOT_FOUND.
	_, err = o.act(h, answer)
	mustCode(t, err, codes.NotFound)

	// An answered request is gone from a later Get.
	after, err := o.get(h, proto.Int64(o.snap.Revision))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(after.GetDiff().GetRequests()); n != 0 {
		t.Errorf("Get still lists %d answered request(s)", n)
	}
}

func TestServeServerEachOpenIsItsOwnSession(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	a, b := h.open(t), h.open(t)
	if a.id == b.id || len(a.id) < 22 {
		t.Fatalf("session ids %q and %q", a.id, b.id)
	}
	if h.opens != 2 {
		t.Errorf("resolve ran %d times for two Opens", h.opens)
	}
	field := fieldNode(a.snap.Node)

	if _, err := a.act(h, setValueAct(a.snap.Revision, field.Id, "from A")); err != nil {
		t.Fatal(err)
	}
	// B's tree and revision are untouched by A's act.
	gb, err := b.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gb.GetSnapshot().Revision != b.snap.Revision || !proto.Equal(gb.GetSnapshot().Node, b.snap.Node) {
		t.Errorf("A's act reached B's session: %v", gb)
	}
	if d, err := b.get(h, proto.Int64(b.snap.Revision)); err != nil || len(d.GetDiff().GetOps()) != 0 {
		t.Errorf("B has a diff it did not make: %v, %v", d, err)
	}

	// B acts; A keeps its own value and history.
	if _, err := b.act(h, setValueAct(b.snap.Revision, field.Id, "from B")); err != nil {
		t.Fatal(err)
	}
	ga, err := a.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := fieldNode(ga.GetSnapshot().Node).GetValue().GetStringValue(); v != "from A" {
		t.Errorf("A's field holds %q", v)
	}

	// Dismissing A leaves B live.
	resp, err := a.act(h, &servev1.Act{Action: &servev1.Act_Dismissed{Dismissed: &servev1.Dismissed{}}})
	if err != nil {
		t.Fatal(err)
	}
	if d := resp.GetDiff(); d == nil || len(d.Ops) != 0 {
		t.Errorf("dismissal answered %v", resp)
	}
	_, err = a.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
	if _, err := b.get(h, nil); err != nil {
		t.Errorf("B's session ended with A's: %v", err)
	}
}

func TestServeServerAuthorizeGatesEveryCall(t *testing.T) {
	var mu sync.Mutex
	deny := false
	var seen []string
	h := newServeHarness(t, nil, func(_ context.Context, id string) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, id)
		if deny {
			return errors.New("caller is not the owner: tenant 42")
		}
		return nil
	})
	o := h.open(t)
	field := fieldNode(o.snap.Node)

	mu.Lock()
	deny = true
	mu.Unlock()

	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello("nfc")})
	st := mustCode(t, err, codes.PermissionDenied)
	if strings.Contains(st.Message(), "tenant") {
		t.Errorf("message %q leaks the host's error", st.Message())
	}
	_, err = o.get(h, nil)
	mustCode(t, err, codes.PermissionDenied)
	_, err = o.act(h, &servev1.Act{Action: &servev1.Act_Dismissed{Dismissed: &servev1.Dismissed{}}})
	mustCode(t, err, codes.PermissionDenied)
	_, err = o.act(h, setValueAct(o.snap.Revision, field.Id, "x"))
	mustCode(t, err, codes.PermissionDenied)

	// The refused calls changed nothing: the owner's session is live.
	mu.Lock()
	deny = false
	mu.Unlock()
	got, err := o.get(h, nil)
	if err != nil {
		t.Fatalf("the session did not survive refused calls: %v", err)
	}
	if got.GetSnapshot().Revision != o.snap.Revision || !proto.Equal(got.GetSnapshot().Node, o.snap.Node) {
		t.Errorf("a refused act changed the tree")
	}
	for _, id := range seen {
		if id != "s1" {
			t.Errorf("authorize saw surface %q", id)
		}
	}
}

func TestServeServerAuthorizeStatusErrorsPassThrough(t *testing.T) {
	h := newServeHarness(t, nil, func(context.Context, string) error {
		return status.Error(codes.Unauthenticated, "sign in")
	})
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello("nfc")})
	mustCode(t, err, codes.Unauthenticated)
}

func TestNewServeServerRequiresAuthorize(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("NewServeServer accepted a nil authorize")
		}
	}()
	NewServeServer(func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{}, serve.Config{}, nil
	}, nil)
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestServeServerDropsASessionIdlePastTheTTL(t *testing.T) {
	clk := &testClock{t: time.Unix(1_000_000, 0)}
	h := newServeHarness(t, nil, nil, WithSessionTTL(time.Minute), withClock(clk.now))
	idle := h.open(t)
	clk.advance(30 * time.Second)
	if _, err := idle.get(h, nil); err != nil {
		t.Fatalf("a session used inside the TTL was dropped: %v", err)
	}
	clk.advance(61 * time.Second)
	_, err := idle.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
}

func (s *ServeServer) liveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.live)
}

func TestServeServerJanitorSweepsAQuietServer(t *testing.T) {
	h := newServeHarness(t, nil, nil, WithSessionTTL(30*time.Millisecond))
	h.open(t)
	h.open(t)
	deadline := time.Now().Add(5 * time.Second)
	for h.srv.liveCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d sessions are still held with no call to sweep them", h.srv.liveCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServeServerPerSurfaceLimitDropsOnlyItsOwnLeastRecentlyUsed(t *testing.T) {
	clk := &testClock{t: time.Unix(1_000_000, 0)}
	h := newServeHarness(t, nil, nil, WithMaxSessionsPerSurface(2), WithMaxSessions(10), withClock(clk.now))
	other := h.openOn(t, "s2")
	clk.advance(time.Second)
	a := h.open(t)
	clk.advance(time.Second)
	b := h.open(t)
	clk.advance(time.Second)
	if _, err := a.get(h, nil); err != nil { // a is now more recent than b
		t.Fatal(err)
	}
	clk.advance(time.Second)
	c := h.open(t) // s1 is at its limit: b, its least recently used, goes

	_, err := b.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
	for name, o := range map[string]opened{"a": a, "c": c, "other surface": other} {
		if _, err := o.get(h, nil); err != nil {
			t.Errorf("session %s was dropped: %v", name, err)
		}
	}
}

func TestServeServerOneSurfacesOpensNeverEvictAnothers(t *testing.T) {
	h := newServeHarness(t, nil, nil, WithMaxSessionsPerSurface(2), WithMaxSessions(10))
	victim := h.openOn(t, "s2")
	for range 50 {
		h.open(t)
	}
	if _, err := victim.get(h, nil); err != nil {
		t.Fatalf("another surface's Opens dropped this session: %v", err)
	}
	if n := h.srv.liveCount(); n != 3 {
		t.Errorf("live sessions = %d, want the victim and two of s1", n)
	}
}

func TestServeServerRefusesAnOpenAtTheServerLimit(t *testing.T) {
	h := newServeHarness(t, nil, nil, WithMaxSessionsPerSurface(2), WithMaxSessions(3))
	first := h.openOn(t, "s2")
	h.open(t)
	h.open(t)
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s2", Hello: serveHello("nfc")})
	if err != nil { // s2 is below its own limit but the server is full
		mustCode(t, err, codes.ResourceExhausted)
	} else {
		t.Fatal("an Open at the server limit was accepted")
	}
	if _, err := first.get(h, nil); err != nil {
		t.Errorf("a refused Open dropped a session: %v", err)
	}
	// A surface at its own limit can still replace its own session.
	if _, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello("nfc")}); err != nil {
		t.Errorf("a surface at its own limit could not replace its own session: %v", err)
	}
	if n := h.srv.liveCount(); n != 3 {
		t.Errorf("live sessions = %d", n)
	}
}

func TestServeServerOpenAfterCloseIsUnavailable(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	h.srv.Close()
	opens := h.opens
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello("nfc")})
	mustCode(t, err, codes.Unavailable)
	// A closed server refuses before it resolves the surface or builds a
	// session. Review of #611.
	if h.opens != opens {
		t.Errorf("an Open after Close ran resolve %d time(s)", h.opens-opens)
	}
	if n := h.srv.liveCount(); n != 0 {
		t.Errorf("%d sessions are held by a closed server", n)
	}
	_, err = o.get(h, nil)
	mustCode(t, err, codes.FailedPrecondition)
}

func TestNewServeServerRefusesNonPositiveLimits(t *testing.T) {
	resolve := func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{}, serve.Config{}, nil
	}
	for name, o := range map[string]ServeOption{
		"ttl":         WithSessionTTL(0),
		"negative":    WithSessionTTL(-time.Second),
		"max":         WithMaxSessions(0),
		"per surface": WithMaxSessionsPerSurface(-1),
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: NewServeServer accepted a non-positive limit", name)
				}
			}()
			NewServeServer(resolve, allowAll, o)
		}()
	}
}

func TestServeNodeToProto(t *testing.T) {
	n := &serve.Node{
		ID: "r/x", Role: "choice", Name: "size", Value: 2,
		Hints: map[string]any{
			"options": []string{"S", "M"}, "gap": 1, "switch": true,
			"ratio": 0.5, "title": "t", "cell": []int{0, 1, 1, 1},
		},
		Actions: []serve.Action{{Kind: "set", Name: "Selected"}},
		Style:   "accent",
		Children: []*serve.Node{
			{ID: "r/x/i", Role: "image", Value: map[string]any{"name": "a.png", "mediaType": "image/png"}},
			{ID: "r/x/n", Role: "text", Value: func() {}},
		},
	}
	p := nodeToServeProto(n)
	if p.Id != "r/x" || p.Role != "choice" || p.Style != "accent" || p.Value.GetIntValue() != 2 {
		t.Errorf("node = %v", p)
	}
	if p.Hints["gap"].GetIntValue() != 1 || !p.Hints["switch"].GetBoolValue() || p.Hints["ratio"].GetFloatValue() != 0.5 ||
		p.Hints["title"].GetStringValue() != "t" {
		t.Errorf("scalar hints = %v", p.Hints)
	}
	if string(p.Hints["options"].GetAnyJson()) != `["S","M"]` || string(p.Hints["cell"].GetAnyJson()) != `[0,1,1,1]` {
		t.Errorf("list hints = %v", p.Hints)
	}
	if string(p.Children[0].Value.GetAnyJson()) != `{"mediaType":"image/png","name":"a.png"}` {
		t.Errorf("image value = %v", p.Children[0].Value)
	}
	if p.Children[1].Value != nil {
		t.Errorf("a value that does not marshal crossed the wire: %v", p.Children[1].Value)
	}
}

// A client that resyncs from a snapshot finds the requests the session
// still waits on there: a Get without since_revision, a since_revision
// past the history, and a stale_snapshot. An answered request is gone.
// Review of #611.
func TestServeServerSnapshotCarriesUnansweredRequests(t *testing.T) {
	h := newServeHarness(t, nil, nil)
	o := h.open(t)
	if n := len(o.snap.GetRequests()); n != 0 {
		t.Fatalf("a fresh session's snapshot lists %d request(s)", n)
	}
	btn := buttonNamed(o.snap.Node, "scan")
	resp, err := o.act(h, invokeAct(o.snap.Revision, btn.Id))
	if err != nil {
		t.Fatal(err)
	}
	want := resp.GetDiff().GetRequests()
	if len(want) != 1 {
		t.Fatalf("requests = %v", want)
	}
	check := func(name string, snap *servev1.Snapshot) {
		t.Helper()
		got := snap.GetRequests()
		if len(got) != 1 || !proto.Equal(got[0], want[0]) {
			t.Errorf("%s: snapshot requests = %v, want %v", name, got, want)
		}
	}

	got, err := o.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	check("Get{}", got.GetSnapshot())
	got, err = o.get(h, proto.Int64(-5))
	if err != nil {
		t.Fatal(err)
	}
	check("Get past the history", got.GetSnapshot())
	stale, err := o.act(h, invokeAct(o.snap.Revision, "r/n:gone"))
	if err != nil {
		t.Fatal(err)
	}
	check("stale_snapshot", stale.GetStaleSnapshot())

	answer := &servev1.Act{Action: &servev1.Act_CapabilityResult{CapabilityResult: &servev1.CapabilityResult{RequestId: want[0].RequestId, Value: "04:AB"}}}
	if _, err := o.act(h, answer); err != nil {
		t.Fatal(err)
	}
	got, err = o.get(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.GetSnapshot().GetRequests()); n != 0 {
		t.Errorf("a snapshot after the answer lists %d request(s)", n)
	}
}

// The history keeps maxServeHistory diffs, and the ones it trims become
// garbage at once: a resliced front would keep them, and the subtrees
// their inserts hold, in the backing array until a later append moved
// it. Checked at several points, since that array moves now and then.
// Review of #611.
func TestServeHistoryTrimDropsWhatItTrims(t *testing.T) {
	e := &serveEntry{surfaceID: "s1", answered: map[string]bool{}}
	var refs []weak.Pointer[servev1.Diff]
	for i := range 3 * maxServeHistory {
		d := e.record("s1", serve.Result{Revision: int64(i + 1), Ops: []serve.Op{{Op: serve.OpRemove, ID: "x"}}})
		refs = append(refs, weak.Make(d))
		if len(refs) <= maxServeHistory || len(refs)%5 != 0 {
			continue
		}
		if len(e.history) != maxServeHistory {
			t.Fatalf("after %d acts the history holds %d diffs, want %d", len(refs), len(e.history), maxServeHistory)
		}
		runtime.GC()
		for j, r := range refs[:len(refs)-maxServeHistory] {
			if r.Value() != nil {
				t.Fatalf("after %d acts the trimmed diff of revision %d is still reachable", len(refs), j+1)
			}
		}
	}
}

// Close means that nothing of the server runs any more, its janitor included.
func TestServeCloseWaitsForTheJanitor(t *testing.T) {
	for range 50 {
		s := NewServeServer(func(context.Context, string) (serve.Surface, serve.Config, error) {
			return serve.Surface{}, serve.Config{}, ErrSurfaceNotFound
		}, allowAll)
		s.Close()
		select {
		case <-s.stopped:
		default:
			t.Fatal("Close returned while the janitor was still running")
		}
		s.Close() // a second Close must not hang
	}
}
