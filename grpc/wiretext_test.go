package grpc

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/serve"

	controlv1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/control/v1"
	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

// notUTF8 is a Latin-1 file name: a Go string that a proto string cannot
// carry. The screen shows its last byte as U+FFFD.
const (
	notUTF8 = "caf\xe9"
	onWire  = "caf\uFFFD"
)

// One value that is not UTF-8 used to make every read of the app fail, and
// to end each attached session.
func TestTextThatIsNotUTF8IsReadAsTheScreenShowsIt(t *testing.T) {
	vm, values := newVM()
	values["Err"] = prop.NewSource(notUTF8)
	values["Rows"] = prop.NewSource([]map[string]any{{notUTF8: notUTF8}})
	app := newTestApp(t, `<Gooey><VStack>
    <Text Name="Head">{{.Note}}</Text>
    <TextBox Name="Box" Text="{{.Note}}" Error="{{.Err}}"/>
  </VStack></Gooey>`, values, func(*markup.Context) { vm.note.Set(notUTF8) })
	h := attachHarness(t, app, vm, Options{})
	ctx := context.Background()

	got, err := h.ctl.GetProperty(ctx, &controlv1.GetPropertyRequest{Name: "Note"})
	if err != nil {
		t.Fatalf("GetProperty: %v", err)
	}
	if s := got.Value.Value.GetStringValue(); s != onWire {
		t.Errorf("Note = %q, want %q", s, onWire)
	}
	if _, err := h.ctl.ListValues(ctx, &controlv1.ListValuesRequest{}); err != nil {
		t.Errorf("ListValues: %v", err)
	}
	tree, err := h.ctl.SnapshotTree(ctx, &controlv1.SnapshotTreeRequest{})
	if err != nil {
		t.Fatalf("SnapshotTree: %v", err)
	}
	head, box := tree.Root.Children[0], tree.Root.Children[1]
	if head.AccessibleName != onWire || box.States.GetInvalid() != onWire || box.SemanticValue.GetStringValue() != onWire {
		t.Errorf("head %q, box %v", head.AccessibleName, box)
	}
	if s := h.screen(); !strings.Contains(s, onWire) {
		t.Errorf("the screen shows other text than the wire carries:\n%s", s)
	}

	a := attach(t, h, &controlv1.Subscription{Properties: true, Names: []string{"Note"}})
	a.welcome()
	h.onUI(func() { vm.note.Set("2 " + notUTF8) })
	ch := a.recv().GetFrame().GetChanges()
	if len(ch) != 1 || ch[0].Value.GetStringValue() != "2 "+onWire {
		t.Errorf("changes = %v", ch)
	}
}

// The same for a served page: one bad reading made its Open fail, and an
// act's or a poll's answer after it.
func TestAServedPageWithTextThatIsNotUTF8Opens(t *testing.T) {
	h := newServeHarness(t, func(context.Context, string) (serve.Surface, serve.Config, error) {
		v := serveValues()
		v["Who"] = notUTF8
		return serve.Surface{ID: "s1", Kind: serve.KindPage, Markup: []byte(strings.Replace(serveFormDoc, "`ntag`", ".Who", 1)), Values: v},
			serve.Config{OnCommand: func(string, string, []string) error { return nil }}, nil
	}, nil)
	o := h.open(t)
	named := func(n *servev1.Node, name string) *servev1.Node {
		return nodeWhere(n, func(n *servev1.Node) bool { return n.Name == name })
	}
	if named(o.snap.Node, onWire) == nil {
		t.Errorf("no node is named %q: %v", onWire, o.snap.Node)
	}
	scan := named(o.snap.Node, "scan")
	resp, err := o.act(h, &servev1.Act{NodeId: scan.GetId(), Action: &servev1.Act_Invoke{Invoke: "Click"}})
	if err != nil {
		t.Fatalf("Act: %v", err)
	}
	if rs := resp.GetDiff().GetRequests(); len(rs) != 1 || rs[0].Args[0] != onWire {
		t.Errorf("requests = %v", rs)
	}
	if err := h.srv.SetValues("s1", map[string]any{"Who": "2 " + notUTF8}); err != nil {
		t.Fatal(err)
	}
	d, err := o.get(h, proto.Int64(resp.GetDiff().GetToRevision()))
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !strings.Contains(d.GetDiff().String(), "2 "+onWire) {
		t.Errorf("diff = %v", d.GetDiff())
	}
}
