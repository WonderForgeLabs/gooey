package grpc

// Package serve/browser writes gooey.serve.v1 by hand, in the proto JSON
// mapping, because a page that holds its own engine cannot afford the
// protobuf runtime. These tests are what keeps it to the contract: for
// every server case of the conformance suite, its JSON has to read back as
// the very message this server sends. They sit here because the root module
// takes no protobuf.

import (
	"math"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"
	"github.com/WonderForgeLabs/gooey/serve/browser"

	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

func sameMessage(t *testing.T, what string, b []byte, err error, got, want proto.Message) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if err := protojson.Unmarshal(b, got); err != nil {
		t.Fatalf("%s: protojson does not read %s: %v", what, b, err)
	}
	if !proto.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, protojson.Format(got), protojson.Format(want))
	}
}

func snapshotOf(s serve.Surface, n *serve.Node, rev int64, waiting []serve.CapabilityRequest) *servev1.Snapshot {
	return &servev1.Snapshot{
		Surface: &servev1.Surface{Id: s.ID, Kind: string(s.Kind), Version: s.Version},
		Node:    nodeToServeProto(n), Revision: rev, Requests: requestsToServeProto(waiting),
	}
}

func diffOf(id string, from, to int64, ops []serve.Op, made []serve.CapabilityRequest) *servev1.Diff {
	d := &servev1.Diff{SurfaceId: id, FromRevision: from, ToRevision: to, Requests: requestsToServeProto(made)}
	for _, o := range ops {
		d.Ops = append(d.Ops, opToServeProto(o))
	}
	return d
}

func TestTheBrowsersJSONIsTheContractsOwn(t *testing.T) {
	opened, diffs := 0, 0
	for _, name := range subdirs(t, conformanceDir+"/server") {
		c := loadServerCase(t, name)
		sess, err := serve.Open(c.surface, serve.Hello{
			RoleSetVersion: int(c.hello.RoleSetVersion), Capabilities: c.hello.Capabilities,
		}, serve.Config{OnCommand: func(string, string, []string) error { return nil }})
		if err != nil {
			continue // a case of what is refused
		}
		t.Cleanup(sess.Close)
		opened++
		was, rev := sess.Snapshot()
		b, err := browser.EncodeSnapshot(c.surface, was, rev, nil)
		sameMessage(t, name+": the snapshot", b, err, &servev1.Snapshot{}, snapshotOf(c.surface, was, rev, nil))

		for i, a := range c.acts {
			raw, err := protojson.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			act, err := browser.DecodeAct(raw)
			want, wantErr := actFromProto(a, c.surface.ID)
			if (err == nil) != (wantErr == nil) {
				t.Errorf("%s: act %d: the browser says %v, the server %v", name, i+1, err, wantErr)
				continue
			}
			if err != nil {
				continue
			}
			act.SurfaceID = want.SurfaceID // the server fills it in
			if g, w := stableJSON(t, act), stableJSON(t, want); string(g) != string(w) {
				t.Errorf("%s: act %d is read as\n%s\nand not as\n%s", name, i+1, g, w)
			}
			made, err := sess.Apply(act)
			now, at := sess.Snapshot()
			if now == nil {
				break
			}
			if err == nil {
				ops := serve.Diff(was, now)
				b, err := browser.EncodeDiff(c.surface.ID, rev, at, ops, made.Requests)
				sameMessage(t, name+": a diff", b, err, &servev1.Diff{}, diffOf(c.surface.ID, rev, at, ops, made.Requests))
				diffs++
			}
			b, err := browser.EncodeSnapshot(c.surface, now, at, sess.Pending())
			sameMessage(t, name+": a later snapshot", b, err, &servev1.Snapshot{}, snapshotOf(c.surface, now, at, sess.Pending()))
			was, rev = now, at
		}
	}
	if opened < 10 || diffs < 10 {
		t.Fatalf("only %d surfaces and %d diffs were compared", opened, diffs)
	}
}

// What the suite's pages do not make: every op, each field emptied, and the
// values that JSON has no word for.
func TestTheBrowsersJSONOfTheRareValues(t *testing.T) {
	full := &serve.Node{ID: "a", Role: gooey.RoleProgress, Name: "é<&", Value: math.Inf(1), Style: "warn",
		States:  gooey.States{Disabled: true, Checked: true, Selected: true, Busy: true, Invalid: "no"},
		Hints:   map[string]any{"i": int64(math.MaxInt64), "f": math.NaN(), "l": []string{"x", "y"}, "b": false, "bad": func() {}},
		Actions: []serve.Action{{Kind: serve.ActionSet, Name: "Text"}}}
	ops := []serve.Op{
		{Op: serve.OpRemove, ID: "z"},
		{Op: serve.OpInsert, ID: "a", Parent: "r", Index: 2, Node: full},
		{Op: serve.OpMove, ID: "b", Parent: "r", Index: 1},
		{Op: serve.OpUpdate, ID: "c", Fields: map[string]any{"name": "", "value": nil, "states": gooey.States{}, "hints": map[string]any{}, "actions": []serve.Action(nil), "style": ""}},
		{Op: serve.OpUpdate, ID: "d", Fields: map[string]any{"value": -math.MaxFloat64, "hints": full.Hints, "actions": full.Actions, "states": full.States}},
	}
	b, err := browser.EncodeDiff("s", 4, 9, ops, []serve.CapabilityRequest{{RequestID: "1", Capability: "nfc", Fn: "Read", NodeID: "a", Args: []string{"", "x"}}})
	got := &servev1.Diff{}
	want := diffOf("s", 4, 9, ops, []serve.CapabilityRequest{{RequestID: "1", Capability: "nfc", Fn: "Read", NodeID: "a", Args: []string{"", "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := protojson.Unmarshal(b, got); err != nil {
		t.Fatalf("protojson does not read %s: %v", b, err)
	}
	// proto.Equal counts two NaNs as equal.
	if !proto.Equal(got, want) {
		t.Errorf("got %s\nwant %s", protojson.Format(got), protojson.Format(want))
	}
}
