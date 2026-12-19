package grpc

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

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
  <Button Name="go" Content="go" Click="{{serve:Command ` + "`approve`" + ` ` + "`now`" + `}}"/>
  <Button Name="scan" Content="scan" Click="{{nfc:Read ` + "`ntag`" + ` | into .Tag}}"/>
  <Text Name="tag">{{.Tag}}</Text>
</VStack></Gooey>`

type hostCall struct {
	surface, name string
	args          []string
}

// serveHarness is a ServeServer behind a bufconn listener.
type serveHarness struct {
	client servev1.ServeClient
	calls  []hostCall
}

func newServeHarness(t *testing.T, resolve func(context.Context, string) (serve.Surface, serve.Config, error)) *serveHarness {
	t.Helper()
	h := &serveHarness{}
	if resolve == nil {
		resolve = func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
			if id != "s1" {
				return serve.Surface{}, serve.Config{}, ErrSurfaceNotFound
			}
			return serve.Surface{
					ID: "s1", Kind: serve.KindPage, Version: 2, Revision: 5,
					Markup: []byte(serveFormDoc),
					Values: map[string]any{"Who": "", "Tag": ""},
				}, serve.Config{OnCommand: func(surfaceID, name string, args []string) error {
					h.calls = append(h.calls, hostCall{surfaceID, name, args})
					if len(args) > 0 && args[0] == "boom" {
						return errors.New("host secret: db password rejected")
					}
					return nil
				}}, nil
		}
	}
	srv := NewServeServer(resolve)
	lis := bufconn.Listen(1 << 20)
	gs := grpcgo.NewServer()
	servev1.RegisterServeServer(gs, srv)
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
		srv.(interface{ Close() }).Close()
	})
	h.client = servev1.NewServeClient(conn)
	return h
}

func serveHello(caps ...string) *servev1.Hello {
	return &servev1.Hello{Client: "test", RoleSetVersion: serve.RoleSetVersion, Capabilities: caps}
}

// open opens s1 for a client that can run the nfc capability, which the
// test document declares.
func (h *serveHarness) open(t *testing.T) *servev1.Snapshot {
	t.Helper()
	caps := []string{"nfc"}
	snap, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello(caps...)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return snap
}

// fieldNode is the TextBox's node: the one of role "field".
func fieldNode(n *servev1.Node) *servev1.Node {
	if n == nil {
		return nil
	}
	if n.Role == "field" {
		return n
	}
	for _, c := range n.Children {
		if f := fieldNode(c); f != nil {
			return f
		}
	}
	return nil
}

func buttonNamed(n *servev1.Node, name string) *servev1.Node {
	if n == nil {
		return nil
	}
	if n.Role == "button" && n.Name == name {
		return n
	}
	for _, c := range n.Children {
		if f := buttonNamed(c, name); f != nil {
			return f
		}
	}
	return nil
}

func setValueAct(id string, rev int64, node, v string) *servev1.Act {
	return &servev1.Act{SurfaceId: id, RevisionSeen: rev, NodeId: node,
		Action: &servev1.Act_SetValue{SetValue: v}}
}

func mustCode(t *testing.T, err error, want codes.Code) *status.Status {
	t.Helper()
	st, ok := status.FromError(err)
	if !ok || st.Code() != want {
		t.Fatalf("error = %v, want code %v", err, want)
	}
	return st
}

func TestServeServerRoundTrip(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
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

	resp, err := h.client.Act(context.Background(), setValueAct("s1", snap.Revision, field.Id, "hello"))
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

	got, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: proto.Int64(snap.Revision)})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !proto.Equal(got.GetDiff(), diff) {
		t.Errorf("Get since %d = %v, want the diff Act returned: %v", snap.Revision, got, diff)
	}

	// Nothing changed since the current revision: an empty diff.
	now, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: proto.Int64(diff.ToRevision)})
	if err != nil {
		t.Fatal(err)
	}
	if d := now.GetDiff(); d == nil || len(d.Ops) != 0 || d.FromRevision != d.ToRevision {
		t.Errorf("Get at the current revision = %v, want an empty diff", now)
	}
}

func TestServeServerStaleActIsAnAnswerNotAnError(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
	resp, err := h.client.Act(context.Background(), setValueAct("s1", snap.Revision, "r/gone", "x"))
	if err != nil {
		t.Fatalf("a stale act is an answer, got error %v", err)
	}
	stale := resp.GetStaleSnapshot()
	if stale == nil {
		t.Fatalf("Act answered %v, want stale_snapshot", resp)
	}
	if stale.Node == nil || stale.Surface.GetId() != "s1" || stale.Revision < snap.Revision {
		t.Errorf("stale snapshot = %v", stale)
	}
	if !proto.Equal(stale.Node, snap.Node) {
		t.Errorf("a stale refusal changed the tree")
	}
}

func TestServeServerGetFallsBackToSnapshot(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)

	for name, since := range map[string]*int64{
		"nothing held":     nil,
		"unknown revision": proto.Int64(snap.Revision - 3),
		"future revision":  proto.Int64(snap.Revision + 9),
	} {
		got, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: since})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.GetSnapshot() == nil || !proto.Equal(got.GetSnapshot().Node, snap.Node) || got.GetSnapshot().Revision != snap.Revision {
			t.Errorf("%s: Get = %v, want the snapshot", name, got)
		}
	}
}

func TestServeServerGetCatchesUpAcrossActs(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
	field := fieldNode(snap.Node)
	last := &servev1.Diff{ToRevision: snap.Revision}
	for _, v := range []string{"a", "ab", "abc"} {
		r, err := h.client.Act(context.Background(), setValueAct("s1", last.ToRevision, field.Id, v))
		if err != nil {
			t.Fatal(err)
		}
		last = r.GetDiff()
	}
	got, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: proto.Int64(snap.Revision)})
	if err != nil {
		t.Fatal(err)
	}
	d := got.GetDiff()
	if d == nil || d.FromRevision != snap.Revision || d.ToRevision != last.ToRevision {
		t.Fatalf("Get across three acts = %v", got)
	}
}

func TestServeServerOpenRefusals(t *testing.T) {
	h := newServeHarness(t, nil)

	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "nope", Hello: serveHello()})
	mustCode(t, err, codes.NotFound)

	old := serveHello()
	old.RoleSetVersion = serve.RoleSetVersion - 1
	_, err = h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: old})
	st := mustCode(t, err, codes.FailedPrecondition)
	if !strings.Contains(st.Message(), "role set") {
		t.Errorf("message %q does not name the role set", st.Message())
	}

	_, err = h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1"})
	mustCode(t, err, codes.InvalidArgument)

	bad := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{ID: "s1", Markup: []byte(`<Gooey xmlns:evil="example.com/x"><Text>a</Text></Gooey>`)}, serve.Config{}, nil
	})
	_, err = bad.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
	st = mustCode(t, err, codes.InvalidArgument)
	if !strings.Contains(st.Message(), "example.com/x") {
		t.Errorf("message %q does not name the refused namespace", st.Message())
	}

	// A capability the hello does not list is a namespace the session
	// does not grant.
	_, err = h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
	mustCode(t, err, codes.InvalidArgument)
}

func TestServeServerHidesResolveFailures(t *testing.T) {
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{}, serve.Config{}, errors.New("dial tcp 10.0.0.9:5432: password authentication failed")
	})
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
	st := mustCode(t, err, codes.Internal)
	if strings.Contains(st.Message(), "10.0.0.9") || strings.Contains(st.Message(), "password") {
		t.Errorf("message %q leaks the host's error", st.Message())
	}
}

func TestServeServerRefusesASurfaceOfAnotherID(t *testing.T) {
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{ID: "other", Markup: []byte(`<Text>a</Text>`)}, serve.Config{}, nil
	})
	_, err := h.client.Open(context.Background(), &servev1.OpenRequest{SurfaceId: "s1", Hello: serveHello()})
	mustCode(t, err, codes.Internal)
}

func TestServeServerRefusesAnActWithNoOrManyKinds(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
	_, err := h.client.Act(context.Background(), &servev1.Act{SurfaceId: "s1", RevisionSeen: snap.Revision, NodeId: "r"})
	mustCode(t, err, codes.InvalidArgument)
}

func TestServeServerActOnASurfaceNotOpen(t *testing.T) {
	h := newServeHarness(t, nil)
	_, err := h.client.Act(context.Background(), setValueAct("s1", 0, "r", "x"))
	mustCode(t, err, codes.FailedPrecondition)
	_, err = h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1"})
	mustCode(t, err, codes.FailedPrecondition)
}

func TestServeServerCommandFlowsToTheHost(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
	btn := buttonNamed(snap.Node, "go")
	if btn == nil {
		t.Fatalf("no go button in %v", snap.Node)
	}
	_, err := h.client.Act(context.Background(), &servev1.Act{SurfaceId: "s1", RevisionSeen: snap.Revision, NodeId: btn.Id,
		Action: &servev1.Act_Invoke{Invoke: "Click"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 1 || h.calls[0].name != "approve" || h.calls[0].surface != "s1" {
		t.Errorf("host calls = %v", h.calls)
	}
}

func TestServeServerHidesHostCommandErrors(t *testing.T) {
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		return serve.Surface{ID: "s1", Markup: []byte(serveFormDoc), Values: map[string]any{"Who": "", "Tag": ""}},
			serve.Config{OnCommand: func(string, string, []string) error {
				return errors.New("host secret: db password rejected")
			}}, nil
	})
	snap := h.open(t)
	btn := buttonNamed(snap.Node, "go")
	_, err := h.client.Act(context.Background(), &servev1.Act{SurfaceId: "s1", RevisionSeen: snap.Revision, NodeId: btn.Id,
		Action: &servev1.Act_Invoke{Invoke: "Click"}})
	st := mustCode(t, err, codes.Internal)
	if strings.Contains(st.Message(), "secret") || strings.Contains(st.Message(), "password") {
		t.Errorf("message %q leaks the host's error", st.Message())
	}
}

func TestServeServerCapabilityFlow(t *testing.T) {
	h := newServeHarness(t, nil)
	snap := h.open(t)
	btn := buttonNamed(snap.Node, "scan")
	resp, err := h.client.Act(context.Background(), &servev1.Act{SurfaceId: "s1", RevisionSeen: snap.Revision, NodeId: btn.Id,
		Action: &servev1.Act_Invoke{Invoke: "Click"}})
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
	got, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: proto.Int64(snap.Revision)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetDiff().GetRequests()) != 1 {
		t.Errorf("Get since %d lost the request: %v", snap.Revision, got)
	}

	answer := &servev1.Act{SurfaceId: "s1", RevisionSeen: rev,
		Action: &servev1.Act_CapabilityResult{CapabilityResult: &servev1.CapabilityResult{RequestId: reqs[0].RequestId, Value: "04:AB"}}}
	done, err := h.client.Act(context.Background(), answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(done.GetDiff().Ops) == 0 {
		t.Errorf("the result changed no node: %v", done)
	}

	// The request is answered once; a second answer, and an unknown
	// id, are NOT_FOUND.
	_, err = h.client.Act(context.Background(), answer)
	mustCode(t, err, codes.NotFound)

	// An answered request is gone from a later Get.
	after, err := h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1", SinceRevision: proto.Int64(snap.Revision)})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(after.GetDiff().GetRequests()); n != 0 {
		t.Errorf("Get still lists %d answered request(s)", n)
	}
}

func TestServeServerOneSessionPerSurface(t *testing.T) {
	opens := 0
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		opens++
		return serve.Surface{ID: "s1", Revision: int64(opens), Markup: []byte(serveFormDoc), Values: map[string]any{"Who": "", "Tag": ""}},
			serve.Config{OnCommand: func(string, string, []string) error { return nil }}, nil
	})
	first := h.open(t)
	field := fieldNode(first.Node)
	if _, err := h.client.Act(context.Background(), setValueAct("s1", first.Revision, field.Id, "typed")); err != nil {
		t.Fatal(err)
	}

	// A second Open replaces the live session: it starts from the stored
	// surface again.
	second := h.open(t)
	if opens != 2 || second.Revision != 2 {
		t.Errorf("opens = %d, revision = %d", opens, second.Revision)
	}
	if v := fieldNode(second.Node).GetValue().GetStringValue(); v != "" {
		t.Errorf("the reopened field holds %q; Open starts from the stored surface", v)
	}

	// Dismissed ends the session.
	resp, err := h.client.Act(context.Background(), &servev1.Act{SurfaceId: "s1", RevisionSeen: second.Revision,
		Action: &servev1.Act_Dismissed{Dismissed: &servev1.Dismissed{}}})
	if err != nil {
		t.Fatal(err)
	}
	if d := resp.GetDiff(); d == nil || len(d.Ops) != 0 {
		t.Errorf("dismissal answered %v", resp)
	}
	_, err = h.client.Get(context.Background(), &servev1.GetRequest{SurfaceId: "s1"})
	mustCode(t, err, codes.FailedPrecondition)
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
