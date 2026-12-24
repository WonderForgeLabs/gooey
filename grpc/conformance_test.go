package grpc

// The served-UI conformance suite. Its fixtures are in ../conformance
// (see its README.md): the server cases run through ServeServer and
// compare with golden wire messages, and the client cases are data a
// React or MAUI client replays.
// `go test ./grpc -run 'Conformance|ClientFixtures' -update` rewrites every golden.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"

	controlv1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/control/v1"
	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

var updateConformance = flag.Bool("update", false, "rewrite the conformance goldens")

const conformanceDir = "../conformance"

// ---- loading ----

// surfaceFile is the optional surface.json of a case.
type surfaceFile struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Version  int64  `json:"version"`
	Revision int64  `json:"revision"`
}

// serverCase is the inputs of one case directory.
type serverCase struct {
	name    string
	surface serve.Surface
	hello   *servev1.Hello
	acts    []*servev1.Act
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func subdirs(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func loadServerCase(t *testing.T, name string) serverCase {
	t.Helper()
	dir := filepath.Join(conformanceDir, "server", name)
	sf := surfaceFile{ID: "s1", Kind: "page", Version: 1, Revision: 1}
	if p := filepath.Join(dir, "surface.json"); fileExists(p) {
		if err := json.Unmarshal(readFile(t, p), &sf); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	vals := map[string]any{}
	if p := filepath.Join(dir, "values.json"); fileExists(p) {
		vals = decodeValues(t, readFile(t, p))
	}
	hello := &servev1.Hello{}
	if err := protojson.Unmarshal(readFile(t, filepath.Join(dir, "hello.json")), hello); err != nil {
		t.Fatalf("%s hello.json: %v", name, err)
	}
	c := serverCase{name: name, hello: hello, surface: serve.Surface{
		ID: sf.ID, Kind: serve.Kind(sf.Kind), Version: sf.Version, Revision: sf.Revision,
		Markup: readFile(t, filepath.Join(dir, "page.gooey")), Values: vals,
	}}
	if p := filepath.Join(dir, "acts.json"); fileExists(p) {
		c.acts = decodeActs(t, readFile(t, p))
	}
	return c
}

// decodeValues reads a values.json: an integer literal is an int, any
// other number a float64, and an array of objects the records of an
// ItemsView.
func decodeValues(t *testing.T, b []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for k, v := range raw {
		out[k] = surfaceValue(t, k, v)
	}
	return out
}

func surfaceValue(t *testing.T, k string, v any) any {
	t.Helper()
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
		f, err := x.Float64()
		if err != nil {
			t.Fatalf("value %q: %v", k, err)
		}
		return f
	case []any:
		rows := []map[string]any{}
		for _, r := range x {
			m, ok := r.(map[string]any)
			if !ok {
				t.Fatalf("value %q: an array holds only objects", k)
			}
			row := map[string]any{}
			for ck, cv := range m {
				row[ck] = surfaceValue(t, ck, cv)
			}
			rows = append(rows, row)
		}
		return rows
	}
	return v
}

func decodeActs(t *testing.T, b []byte) []*servev1.Act {
	t.Helper()
	var raws []json.RawMessage
	if err := json.Unmarshal(b, &raws); err != nil {
		t.Fatal(err)
	}
	var out []*servev1.Act
	for _, r := range raws {
		a := &servev1.Act{}
		if err := protojson.Unmarshal(r, a); err != nil {
			t.Fatalf("act %s: %v", r, err)
		}
		out = append(out, a)
	}
	return out
}

// ---- stable JSON ----

// stableJSON is protojson's output with its keys sorted and indented by
// two spaces: protojson itself varies its whitespace between builds on
// purpose, so a golden cannot hold its raw output.
func stableJSON(t *testing.T, v any) []byte {
	t.Helper()
	if m, ok := v.(proto.Message); ok {
		b, err := protojson.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		v = json.RawMessage(b)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(generic); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ---- goldens ----

// checkGoldens compares got with the files of dir. With -update it
// rewrites them (and removes files in dir that got no longer holds).
func checkGoldens(t *testing.T, dir string, got map[string][]byte) {
	t.Helper()
	if *updateConformance {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range goldenNames(t, dir) {
			if _, ok := got[n]; !ok {
				if err := os.Remove(filepath.Join(dir, n)); err != nil {
					t.Fatal(err)
				}
			}
		}
		for n, b := range got {
			if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	for n, b := range got {
		want, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Errorf("%s: no golden (run with -update): %v", filepath.Join(dir, n), err)
			continue
		}
		if !bytes.Equal(want, b) {
			t.Errorf("%s differs from the server's output:\n--- golden\n%s\n--- got\n%s", filepath.Join(dir, n), want, b)
		}
	}
	for _, n := range goldenNames(t, dir) {
		if _, ok := got[n]; !ok {
			t.Errorf("%s: a golden the case no longer makes", filepath.Join(dir, n))
		}
	}
}

func goldenNames(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// ---- server cases ----

type hostCommand struct {
	Name string   `json:"name"`
	Args []string `json:"args,omitempty"`
}

// serverFor makes a ServeServer over c's one surface. The commands the
// session's serve:Commands fire are appended to *cmds.
func serverFor(t *testing.T, c serverCase, cmds *[]hostCommand) *ServeServer {
	t.Helper()
	srv := NewServeServer(func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		if id != c.surface.ID {
			return serve.Surface{}, serve.Config{}, ErrSurfaceNotFound
		}
		s := c.surface
		s.Values = copyValues(c.surface.Values)
		return s, serve.Config{OnCommand: func(_, name string, args []string) error {
			*cmds = append(*cmds, hostCommand{name, args})
			return nil
		}}, nil
	}, func(context.Context, string) error { return nil })
	t.Cleanup(srv.Close)
	return srv
}

func copyValues(v map[string]any) map[string]any {
	out := map[string]any{}
	for k, x := range v {
		if rows, ok := x.([]map[string]any); ok {
			cp := make([]map[string]any, len(rows))
			for i, r := range rows {
				cp[i] = map[string]any{}
				for rk, rv := range r {
					cp[i][rk] = rv
				}
			}
			x = cp
		}
		out[k] = x
	}
	return out
}

// errorJSON is how a refusal reads on the wire: its gRPC code and message.
func errorJSON(err error) map[string]any {
	st := status.Convert(err)
	return map[string]any{"code": codeName(st.Code()), "message": st.Message()}
}

// codeName is a gRPC code's canonical name, such as INVALID_ARGUMENT.
func codeName(c codes.Code) string {
	var out []rune
	for i, r := range c.String() {
		if i > 0 && r >= 'A' && r <= 'Z' {
			out = append(out, '_')
		}
		out = append(out, r)
	}
	return strings.ToUpper(string(out))
}

// runServerCase runs c and returns the golden files it makes, by name:
// 0.snapshot.json (or 0.refused.json) for the Open, and <n>.result.json
// for the n-th act.
func runServerCase(t *testing.T, c serverCase) map[string][]byte {
	t.Helper()
	var cmds []hostCommand
	srv := serverFor(t, c, &cmds)
	got := map[string][]byte{}
	resp, err := srv.Open(context.Background(), &servev1.OpenRequest{SurfaceId: c.surface.ID, Hello: c.hello})
	if err != nil {
		got["0.refused.json"] = stableJSON(t, map[string]any{"error": errorJSON(err)})
		if len(c.acts) > 0 {
			t.Fatalf("%s: the open was refused, so its acts never run", c.name)
		}
		return got
	}
	got["0.snapshot.json"] = stableJSON(t, resp.Snapshot)
	for i, a := range c.acts {
		cmds = nil
		ar, err := srv.Act(context.Background(), &servev1.ActRequest{SessionId: resp.SessionId, Act: a})
		out := map[string]any{}
		switch {
		case err != nil:
			out["error"] = errorJSON(err)
		case ar.GetStaleSnapshot() != nil:
			out["stale_snapshot"] = json.RawMessage(mustProtoJSON(t, ar.GetStaleSnapshot()))
		default:
			out["diff"] = json.RawMessage(mustProtoJSON(t, ar.GetDiff()))
		}
		if len(cmds) > 0 {
			out["commands"] = cmds
		}
		got[fmt.Sprintf("%d.result.json", i+1)] = stableJSON(t, out)
	}
	return got
}

func mustProtoJSON(t *testing.T, m proto.Message) []byte {
	t.Helper()
	b, err := protojson.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestServerConformance(t *testing.T) {
	names := subdirs(t, filepath.Join(conformanceDir, "server"))
	if len(names) == 0 {
		t.Fatal("no server cases in " + conformanceDir)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c := loadServerCase(t, name)
			checkGoldens(t, filepath.Join(conformanceDir, "server", name, "want"), runServerCase(t, c))
		})
	}
}

// ---- proto to serve, as a client reads the wire ----

func valueFromProtoConf(t *testing.T, tv *controlv1.TypedValue) any {
	t.Helper()
	switch k := tv.GetKind().(type) {
	case nil:
		return nil
	case *controlv1.TypedValue_StringValue:
		return k.StringValue
	case *controlv1.TypedValue_IntValue:
		return k.IntValue
	case *controlv1.TypedValue_BoolValue:
		return k.BoolValue
	case *controlv1.TypedValue_FloatValue:
		return k.FloatValue
	case *controlv1.TypedValue_AnyJson:
		var v any
		if err := json.Unmarshal(k.AnyJson, &v); err != nil {
			t.Fatalf("any_json %s: %v", k.AnyJson, err)
		}
		return v
	}
	t.Fatalf("a served value has the TypedValue case %T", tv.GetKind())
	return nil
}

func hintsFromProto(t *testing.T, h map[string]*controlv1.TypedValue) map[string]any {
	t.Helper()
	if len(h) == 0 {
		return nil
	}
	out := map[string]any{}
	for k, v := range h {
		out[k] = valueFromProtoConf(t, v)
	}
	return out
}

func statesFromProto(s *servev1.States) gooey.States {
	return gooey.States{Disabled: s.GetDisabled(), Checked: s.GetChecked(), Selected: s.GetSelected(), Busy: s.GetBusy(), Invalid: s.GetInvalid()}
}

func actionsFromProto(as []*servev1.Action) []serve.Action {
	var out []serve.Action
	for _, a := range as {
		out = append(out, serve.Action{Kind: a.Kind, Name: a.Name})
	}
	return out
}

func nodeFromProtoConf(t *testing.T, n *servev1.Node) *serve.Node {
	t.Helper()
	if n == nil {
		return nil
	}
	out := &serve.Node{
		ID: n.Id, Role: gooey.Role(n.Role), Name: n.Name, Value: valueFromProtoConf(t, n.Value),
		States: statesFromProto(n.States), Hints: hintsFromProto(t, n.Hints),
		Actions: actionsFromProto(n.Actions), Style: n.Style,
	}
	for _, c := range n.Children {
		out.Children = append(out.Children, nodeFromProtoConf(t, c))
	}
	return out
}

func opFromProto(t *testing.T, o *servev1.Op) serve.Op {
	t.Helper()
	out := serve.Op{ID: o.Id, Parent: o.Parent, Index: int(o.Index), Node: nodeFromProtoConf(t, o.Node)}
	switch o.Op {
	case servev1.OpKind_OP_KIND_INSERT:
		out.Op = serve.OpInsert
	case servev1.OpKind_OP_KIND_REMOVE:
		out.Op = serve.OpRemove
	case servev1.OpKind_OP_KIND_MOVE:
		out.Op = serve.OpMove
	case servev1.OpKind_OP_KIND_UPDATE:
		out.Op = serve.OpUpdate
		f := map[string]any{}
		nf := o.Fields
		if nf.Name != nil {
			f["name"] = *nf.Name
		}
		if nf.Value != nil {
			f["value"] = valueFromProtoConf(t, nf.Value)
		}
		if nf.States != nil {
			f["states"] = statesFromProto(nf.States)
		}
		if nf.Hints != nil {
			f["hints"] = hintsFromProto(t, nf.Hints.Values)
		}
		if nf.Actions != nil {
			f["actions"] = actionsFromProto(nf.Actions.Actions)
		}
		if nf.Style != nil {
			f["style"] = *nf.Style
		}
		out.Fields = f
	default:
		t.Fatalf("op %q has the kind %v", o.Id, o.Op)
	}
	return out
}

// ---- the client dump ----

// dumpEntry is one node of a client dump.
type dumpEntry struct {
	ID     string          `json:"id"`
	Role   string          `json:"role"`
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value"`
	States json.RawMessage `json:"states"`
	Style  string          `json:"style,omitempty"`
}

// dumpOf is the pre-order list of {id, role, name, value, states, style} of
// n, with value and states as the proto JSON of their messages.
func dumpOf(t *testing.T, n *serve.Node) []byte {
	t.Helper()
	var list []dumpEntry
	var walk func(*serve.Node)
	walk = func(n *serve.Node) {
		e := dumpEntry{ID: n.ID, Role: string(n.Role), Name: n.Name, Style: n.Style, Value: json.RawMessage("null"),
			States: mustProtoJSON(t, statesToServeProto(n.States))}
		if tv := serveValueToProto(n.Value); tv != nil {
			e.Value = mustProtoJSON(t, tv)
		}
		list = append(list, e)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	return stableJSON(t, list)
}

// ---- client cases ----

// clientSource is a client case's source.json: the server case its page,
// values and hello come from. Its acts run in order, then each entry of
// rebuilds.json (values that replace the surface's current ones, as when
// a host rebuilds the surface) is one more step.
type clientSource struct {
	Server string `json:"server"`
	NoActs bool   `json:"noActs"`
}

// clientGoldens makes snapshot.json, diffs.json and want.dump.json of the
// case in dir, and returns the final tree.
func clientGoldens(t *testing.T, dir string) (map[string][]byte, *serve.Node) {
	t.Helper()
	var src clientSource
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "source.json")), &src); err != nil {
		t.Fatal(err)
	}
	c := loadServerCase(t, src.Server)
	var rebuilds []map[string]any
	if p := filepath.Join(dir, "rebuilds.json"); fileExists(p) {
		var raws []json.RawMessage
		if err := json.Unmarshal(readFile(t, p), &raws); err != nil {
			t.Fatal(err)
		}
		for _, r := range raws {
			rebuilds = append(rebuilds, decodeValues(t, r))
		}
	}
	h := serve.Hello{Client: c.hello.Client, RoleSetVersion: int(c.hello.RoleSetVersion), Capabilities: c.hello.Capabilities}
	cfg := serve.Config{OnCommand: func(string, string, []string) error { return nil }}
	sess, err := serve.Open(c.surface, h, cfg)
	if err != nil {
		t.Fatalf("%s: %v", src.Server, err)
	}
	defer sess.Close()
	tree, rev := sess.Snapshot()
	surf := &servev1.Surface{Id: c.surface.ID, Kind: string(c.surface.Kind), Version: c.surface.Version}
	snap := &servev1.Snapshot{Surface: surf, Node: nodeToServeProto(tree), Revision: rev}
	diffs := []json.RawMessage{}
	addDiff := func(from, to int64, ops []serve.Op, reqs []serve.CapabilityRequest) {
		d := &servev1.Diff{SurfaceId: c.surface.ID, FromRevision: from, ToRevision: to}
		for _, o := range ops {
			d.Ops = append(d.Ops, opToServeProto(o))
		}
		for _, r := range reqs {
			d.Requests = append(d.Requests, &servev1.CapabilityRequest{RequestId: r.RequestID, Capability: r.Capability, Fn: r.Fn, NodeId: r.NodeID, Args: r.Args})
		}
		diffs = append(diffs, mustProtoJSON(t, d))
	}
	acts := c.acts
	if src.NoActs {
		acts = nil
	}
	for i, a := range acts {
		act, err := actFromProto(a, c.surface.ID)
		if err != nil {
			t.Fatal(err)
		}
		res, err := sess.Apply(act)
		if errors.Is(err, serve.ErrStale) {
			t.Fatalf("%s act %d: a client case holds no stale act", dir, i+1)
		}
		if err != nil {
			// The server refused the act and changed nothing: there is
			// no diff for a client to apply.
			continue
		}
		if res.Revision != rev {
			addDiff(rev, res.Revision, res.Ops, res.Requests)
			rev = res.Revision
		}
	}
	for _, over := range rebuilds {
		vals := sess.Values()
		for k, v := range over {
			vals[k] = v
		}
		s2 := c.surface
		s2.Values = vals
		next, err := serve.Open(s2, h, cfg)
		if err != nil {
			t.Fatal(err)
		}
		now, _ := next.Snapshot()
		next.Close()
		prev, _ := sess.Snapshot()
		addDiff(rev, rev+1, serve.Diff(prev, now), nil)
		rev++
		// The case goes on from the rebuilt surface.
		sess.Close()
		s2.Revision = rev
		if sess, err = serve.Open(s2, h, cfg); err != nil {
			t.Fatal(err)
		}
	}
	final, _ := sess.Snapshot()
	return map[string][]byte{
		"snapshot.json":  stableJSON(t, snap),
		"diffs.json":     stableJSON(t, diffs),
		"want.dump.json": dumpOf(t, final),
	}, final
}

// applyFixtures does what a client does with a case's snapshot.json and
// diffs.json, with serve.Apply, and returns the tree it ends with.
func applyFixtures(t *testing.T, dir string) *serve.Node {
	t.Helper()
	snap := &servev1.Snapshot{}
	if err := protojson.Unmarshal(readFile(t, filepath.Join(dir, "snapshot.json")), snap); err != nil {
		t.Fatal(err)
	}
	tree := nodeFromProtoConf(t, snap.Node)
	var raws []json.RawMessage
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "diffs.json")), &raws); err != nil {
		t.Fatal(err)
	}
	rev := snap.Revision
	for i, r := range raws {
		d := &servev1.Diff{}
		if err := protojson.Unmarshal(r, d); err != nil {
			t.Fatalf("diff %d: %v", i, err)
		}
		if d.FromRevision != rev {
			t.Fatalf("diff %d goes from revision %d; the client holds %d", i, d.FromRevision, rev)
		}
		var ops []serve.Op
		for _, o := range d.Ops {
			ops = append(ops, opFromProto(t, o))
		}
		var err error
		if tree, err = serve.Apply(tree, ops); err != nil {
			t.Fatalf("diff %d: %v", i, err)
		}
		rev = d.ToRevision
	}
	return tree
}

// tapFile is one entry of taps.json: what a person did on a node. A
// "tap" presses a button or a row, flips a check or opens a tab; an
// "input" gives a field its text or a choice its index in value; a
// "capability" is the device's answer to a request, with the request id
// in node and the answer in value. ActNode names the node the act is
// for when it is not the node tapped: a tab or a row is tapped, and the
// act sets its Tabs or ItemsView.
type tapEntry struct {
	Gesture string `json:"gesture"`
	Node    string `json:"node"`
	ActNode string `json:"actNode"`
	Value   string `json:"value"`
}

// checkTaps replays want.acts.json on a fresh server over the case's
// surface, so each act is one the server accepts.
func checkTaps(t *testing.T, dir string) {
	t.Helper()
	var src clientSource
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "source.json")), &src); err != nil {
		t.Fatal(err)
	}
	var taps []tapEntry
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "taps.json")), &taps); err != nil {
		t.Fatal(err)
	}
	acts := decodeActs(t, readFile(t, filepath.Join(dir, "want.acts.json")))
	if len(taps) != len(acts) {
		t.Fatalf("%s: %d taps and %d acts", dir, len(taps), len(acts))
	}
	c := loadServerCase(t, src.Server)
	var cmds []hostCommand
	srv := serverFor(t, c, &cmds)
	resp, err := srv.Open(context.Background(), &servev1.OpenRequest{SurfaceId: c.surface.ID, Hello: c.hello})
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range acts {
		tp := taps[i]
		switch tp.Gesture {
		case "capability":
			if a.GetCapabilityResult().GetRequestId() != tp.Node || a.GetCapabilityResult().GetValue() != tp.Value {
				t.Errorf("tap %d: the act %v does not answer request %q with %q", i, a, tp.Node, tp.Value)
			}
		case "tap", "input":
			want := tp.Node
			if tp.ActNode != "" {
				want = tp.ActNode
			}
			if a.NodeId != want {
				t.Errorf("tap %d: the act is for %q, want %q", i, a.NodeId, want)
			}
			if tp.Gesture == "input" && a.GetSetValue() != tp.Value {
				t.Errorf("tap %d: the act sets %q, the input is %q", i, a.GetSetValue(), tp.Value)
			}
		default:
			t.Errorf("tap %d: unknown gesture %q", i, tp.Gesture)
		}
		// A stale_snapshot comes back with no error, so accepted means a
		// diff. A tap that only runs a host command moves no revision.
		ar, err := srv.Act(context.Background(), &servev1.ActRequest{SessionId: resp.SessionId, Act: a})
		switch {
		case err != nil:
			t.Errorf("tap %d: the server refused its act %v: %v", i, a, err)
		case ar.GetStaleSnapshot() != nil:
			t.Errorf("tap %d: the server answered its act %v with a stale snapshot and applied nothing", i, a)
		case ar.GetDiff() == nil:
			t.Errorf("tap %d: the server answered its act %v with no diff: %v", i, a, ar)
		}
	}
}

// refusalFile is a client case's want.refusal.json: a snapshot the
// client must refuse to draw.
type refusalFile struct {
	Reason string `json:"reason"`
	Role   string `json:"role"`
	Node   string `json:"node"`
}

func TestClientFixturesMatchServer(t *testing.T) {
	names := subdirs(t, filepath.Join(conformanceDir, "client"))
	if len(names) == 0 {
		t.Fatal("no client cases in " + conformanceDir)
	}
	for _, name := range names {
		dir := filepath.Join(conformanceDir, "client", name)
		t.Run(name, func(t *testing.T) {
			if fileExists(filepath.Join(dir, "want.refusal.json")) {
				checkRefusal(t, dir)
				return
			}
			got, final := clientGoldens(t, dir)
			generated := map[string][]byte{}
			for n, b := range got {
				generated[n] = b
			}
			checkGoldensIn(t, dir, generated)
			if *updateConformance {
				return
			}
			if applied := dumpOf(t, applyFixtures(t, dir)); !bytes.Equal(applied, got["want.dump.json"]) {
				t.Errorf("snapshot.json plus diffs.json, applied with serve.Apply, dump as\n%s\nwant\n%s", applied, got["want.dump.json"])
			}
			if !bytes.Equal(dumpOf(t, final), got["want.dump.json"]) {
				t.Error("the dump of the session's own final tree differs from want.dump.json")
			}
			if fileExists(filepath.Join(dir, "taps.json")) {
				checkTaps(t, dir)
			}
		})
	}
}

// checkGoldensIn is checkGoldens for a directory that also holds the
// case's inputs: only the files in got are goldens.
func checkGoldensIn(t *testing.T, dir string, got map[string][]byte) {
	t.Helper()
	for n, b := range got {
		p := filepath.Join(dir, n)
		if *updateConformance {
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("%s: no golden (run with -update): %v", p, err)
			continue
		}
		if !bytes.Equal(want, b) {
			t.Errorf("%s differs from the server's output:\n--- golden\n%s\n--- got\n%s", p, want, b)
		}
	}
}

func checkRefusal(t *testing.T, dir string) {
	t.Helper()
	var want refusalFile
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "want.refusal.json")), &want); err != nil {
		t.Fatal(err)
	}
	snap := &servev1.Snapshot{}
	if err := protojson.Unmarshal(readFile(t, filepath.Join(dir, "snapshot.json")), snap); err != nil {
		t.Fatal(err)
	}
	if want.Reason != "unknown_role" {
		t.Fatalf("unknown refusal reason %q", want.Reason)
	}
	known := map[string]bool{}
	for _, r := range serve.RoleSetV1() {
		known[string(r)] = true
	}
	var unknown []string
	var walk func(*servev1.Node)
	walk = func(n *servev1.Node) {
		if !known[n.Role] {
			unknown = append(unknown, n.Id+":"+n.Role)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(snap.Node)
	if !slices.Equal(unknown, []string{want.Node + ":" + want.Role}) {
		t.Errorf("the snapshot's nodes outside role set v%d are %v, want %s:%s", serve.RoleSetVersion, unknown, want.Node, want.Role)
	}
}

// ---- the fixtures hold what their README says ----

// Every role-set role is drawn by some server case, and no server case
// draws a node whose role is outside the role set, the empty role
// included: a client refuses such a snapshot (refuse-unknown-role).
func TestConformanceCasesCoverTheRoleSet(t *testing.T) {
	seen, styles := map[string]bool{}, map[string]bool{}
	inSet := map[string]bool{}
	for _, r := range serve.RoleSetV1() {
		inSet[string(r)] = true
	}
	for _, name := range subdirs(t, filepath.Join(conformanceDir, "server")) {
		p := filepath.Join(conformanceDir, "server", name, "want", "0.snapshot.json")
		if !fileExists(p) {
			continue
		}
		snap := &servev1.Snapshot{}
		if err := protojson.Unmarshal(readFile(t, p), snap); err != nil {
			t.Fatal(err)
		}
		var walk func(*servev1.Node)
		walk = func(n *servev1.Node) {
			seen[n.Role], styles[n.Style] = true, true
			if !inSet[n.Role] {
				t.Errorf("server case %s: node %s has the role %q, which is outside role set v%d", name, n.Id, n.Role, serve.RoleSetVersion)
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(snap.Node)
	}
	var missing []string
	for _, r := range serve.RoleSetV1() {
		if !seen[string(r)] {
			missing = append(missing, string(r))
		}
	}
	for _, s := range gooey.StyleTokens() {
		if !styles[s] {
			missing = append(missing, "style "+s)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("no server case draws %v", missing)
	}
}
