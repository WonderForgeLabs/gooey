package serve

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

func nd(id string, role gooey.Role, kids ...*Node) *Node {
	return &Node{ID: id, Role: role, Name: id, Children: kids}
}

func item(id string) *Node { return nd(id, gooey.RoleItem) }

func list(id string, kids ...*Node) *Node { return nd(id, gooey.RoleList, kids...) }

func stack(kids ...*Node) *Node { return nd("root", gooey.RoleStack, kids...) }

func TestDiffApplyRoundTrips(t *testing.T) {
	withValue := func(n *Node, v any) *Node { n.Value = v; return n }
	withStates := func(n *Node, s gooey.States) *Node { n.States = s; return n }
	withHints := func(n *Node, h map[string]any) *Node { n.Hints = h; return n }

	cases := []struct {
		name     string
		old, new *Node
	}{
		{"reorder keyed items",
			stack(list("l", item("k:a"), item("k:b"), item("k:c"))),
			stack(list("l", item("k:c"), item("k:a"), item("k:b")))},
		{"insert in the middle",
			stack(list("l", item("k:a"), item("k:c"))),
			stack(list("l", item("k:a"), item("k:b"), item("k:c")))},
		{"remove a subtree",
			stack(list("l", nd("k:a", gooey.RoleGroup, item("x"), item("y")), item("k:b"))),
			stack(list("l", item("k:b")))},
		{"move across parents",
			stack(list("l1", item("a"), item("b")), list("l2", item("c"))),
			stack(list("l1", item("a")), list("l2", item("c"), item("b")))},
		{"move a subtree across parents",
			stack(list("l1", nd("g", gooey.RoleGroup, item("a"), item("b"))), list("l2")),
			stack(list("l1"), list("l2", nd("g", gooey.RoleGroup, item("a"), item("b"))))},
		{"move a node out of its own child",
			stack(nd("x", gooey.RoleGroup, nd("y", gooey.RoleGroup, item("z")))),
			stack(nd("y", gooey.RoleGroup, nd("x", gooey.RoleGroup), item("z")))},
		{"role change",
			stack(nd("w", gooey.RoleText), item("a")),
			stack(nd("w", gooey.RoleButton), item("a"))},
		{"role change keeps a child that moved out",
			stack(nd("w", gooey.RoleGroup, item("a")), list("l")),
			stack(nd("w", gooey.RoleList), list("l", item("a")))},
		{"role change over a child that stays",
			stack(nd("w", gooey.RoleGroup, item("a"))),
			stack(nd("w", gooey.RoleList, item("a")))},
		{"value change",
			stack(withValue(nd("f", gooey.RoleField), "a")),
			stack(withValue(nd("f", gooey.RoleField), 3))},
		{"value to image map",
			stack(withValue(nd("i", gooey.RoleImage), nil)),
			stack(withValue(nd("i", gooey.RoleImage), map[string]any{"name": "x", "mediaType": "image/png"}))},
		{"states change",
			stack(withStates(nd("c", gooey.RoleCheck), gooey.States{})),
			stack(withStates(nd("c", gooey.RoleCheck), gooey.States{Checked: true, Invalid: "bad"}))},
		{"hints change",
			stack(withHints(nd("c", gooey.RoleChoice), map[string]any{"options": []string{"a"}, "n": 1})),
			stack(withHints(nd("c", gooey.RoleChoice), map[string]any{"options": []string{"a", "b"}, "n": 1}))},
		{"hints appear and vanish",
			stack(withHints(nd("a", gooey.RoleText), map[string]any{"k": true}), nd("b", gooey.RoleText)),
			stack(nd("a", gooey.RoleText), withHints(nd("b", gooey.RoleText), map[string]any{"k": true}))},
		{"name actions style",
			stack(nd("b", gooey.RoleButton)),
			func() *Node {
				b := nd("b", gooey.RoleButton)
				b.Name, b.Style = "Go", "primary"
				b.Actions = []Action{{ActionInvoke, "Click"}}
				return stack(b)
			}()},
		{"everything at once",
			stack(
				list("l", item("k:a"), item("k:b"), nd("k:c", gooey.RoleGroup, item("c1"))),
				withValue(nd("f", gooey.RoleField), "x"),
				nd("w", gooey.RoleText),
				list("l2", item("k:d")),
			),
			stack(
				withValue(nd("f", gooey.RoleField), "y"),
				list("l2", item("k:d"), item("k:b"), item("k:new")),
				list("l", item("k:c"), item("k:a")),
				nd("w", gooey.RoleButton),
			)},
		{"move into a newly inserted parent",
			stack(item("a"), item("b")),
			stack(nd("g", gooey.RoleGroup, item("b")), item("a"))},
		{"move out of a removed parent",
			stack(nd("g", gooey.RoleGroup, item("a"), item("b")), item("c")),
			stack(item("c"), item("b"))},
		{"root replaced", nd("r1", gooey.RoleStack, item("a")), nd("r2", gooey.RoleStack, item("a"))},
		{"nil old", nil, stack(item("a"))},
		{"nil new", stack(item("a")), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, beforeNew := dumpOrNil(t, c.old), dumpOrNil(t, c.new)
			ops := Diff(c.old, c.new)
			got, err := Apply(c.old, ops)
			if err != nil {
				t.Fatalf("Apply: %v\nops: %+v", err, ops)
			}
			if dumpOrNil(t, got) != dumpOrNil(t, c.new) {
				t.Fatalf("round trip differs\n got %s\nwant %s\nops %+v", dumpOrNil(t, got), dumpOrNil(t, c.new), ops)
			}
			if dumpOrNil(t, c.old) != before || dumpOrNil(t, c.new) != beforeNew {
				t.Fatal("Diff or Apply mutated an input")
			}
			if again := Diff(got, c.new); len(again) != 0 {
				t.Fatalf("diff of the result is not empty: %+v", again)
			}
		})
	}
}

func dumpOrNil(t *testing.T, n *Node) string {
	t.Helper()
	if n == nil {
		return "nil"
	}
	return dump(t, n)
}

func TestDiffOfEqualTreesIsEmpty(t *testing.T) {
	mk := func() *Node {
		a := nd("a", gooey.RoleField)
		a.Value = map[string]any{"name": "x"}
		a.Hints = map[string]any{"options": []string{"p", "q"}}
		a.Actions = []Action{{ActionSet, "Text"}}
		return stack(list("l", item("k:a"), item("k:b")), a)
	}
	if ops := Diff(mk(), mk()); len(ops) != 0 {
		t.Fatalf("got %+v", ops)
	}
	if ops := Diff(nil, nil); len(ops) != 0 {
		t.Fatalf("got %+v", ops)
	}
}

func TestDiffUpdateCarriesOnlyChangedFields(t *testing.T) {
	old := stack(nd("f", gooey.RoleField))
	nw := stack(nd("f", gooey.RoleField))
	nw.Children[0].Value = "hi"
	nw.Children[0].States = gooey.States{Busy: true}
	ops := Diff(old, nw)
	if len(ops) != 1 || ops[0].Op != "update" || ops[0].ID != "f" {
		t.Fatalf("got %+v", ops)
	}
	var keys []string
	for k := range ops[0].Fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"states", "value"}) {
		t.Fatalf("fields %v", keys)
	}
}

func TestDiffRoleChangeIsRemoveInsert(t *testing.T) {
	old := stack(nd("w", gooey.RoleText))
	nw := stack(nd("w", gooey.RoleButton))
	ops := Diff(old, nw)
	if len(ops) != 2 || ops[0].Op != "remove" || ops[0].ID != "w" ||
		ops[1].Op != "insert" || ops[1].Parent != "root" || ops[1].Index != 0 ||
		ops[1].Node == nil || ops[1].Node.Role != gooey.RoleButton {
		t.Fatalf("got %+v", ops)
	}
}

func TestDiffOrdersRemovesThenMovesAndInsertsThenUpdates(t *testing.T) {
	old := stack(list("l", item("a"), item("b")), nd("f", gooey.RoleField))
	nw := stack(list("l", item("b"), item("n")), nd("f", gooey.RoleField))
	nw.Children[1].Name = "changed"
	ops := Diff(old, nw)
	var kinds []string
	for _, o := range ops {
		kinds = append(kinds, o.Op)
	}
	if !slices.Equal(kinds, []string{"remove", "insert", "update"}) {
		t.Fatalf("got %v", kinds)
	}
}

func TestApplyIsStrict(t *testing.T) {
	base := func() *Node { return stack(list("l", item("a"))) }
	bad := map[string]Op{
		"remove unknown":             {Op: "remove", ID: "zz"},
		"insert dup id":              {Op: "insert", Parent: "l", Node: item("a")},
		"insert dup nested":          {Op: "insert", Parent: "l", Node: nd("n", gooey.RoleGroup, item("root"))},
		"insert no parent":           {Op: "insert", Parent: "zz", Node: item("n")},
		"insert bad index":           {Op: "insert", Parent: "l", Index: 5, Node: item("n")},
		"insert no node":             {Op: "insert", Parent: "l"},
		"move unknown":               {Op: "move", ID: "zz", Parent: "l"},
		"move no parent":             {Op: "move", ID: "a", Parent: "zz"},
		"move into self":             {Op: "move", ID: "l", Parent: "a"},
		"move bad index":             {Op: "move", ID: "a", Parent: "root", Index: 9},
		"update unknown":             {Op: "update", ID: "zz", Fields: map[string]any{"name": "x"}},
		"update bad field":           {Op: "update", ID: "a", Fields: map[string]any{"role": "x"}},
		"update bad type":            {Op: "update", ID: "a", Fields: map[string]any{"name": 3}},
		"insert root into non-empty": {Op: "insert", Node: item("n")},
		"insert root with index":     {Op: "insert", Index: 1, Node: item("n")},
		"move the root":              {Op: "move", ID: "root", Parent: "l"},
		"unknown op":                 {Op: "frob", ID: "a"},
	}
	for name, op := range bad {
		t.Run(name, func(t *testing.T) {
			tree := base()
			before := dump(t, tree)
			if _, err := Apply(tree, []Op{op}); err == nil {
				t.Fatal("want an error")
			}
			if dump(t, tree) != before {
				t.Fatal("input mutated")
			}
		})
	}
}

// Ruling 17: an empty child list is nil, so a tree built from real
// markup round trips when an ItemsView gains or loses its rows.
func TestDiffApplyRoundTripsRealItemsViewTrees(t *testing.T) {
	row := func(id string) map[string]any { return map[string]any{"ID": id, "Label": id} }
	for _, c := range []struct {
		name          string
		before, after []map[string]any
	}{
		{"one row to none", []map[string]any{row("a")}, nil},
		{"none to one row", nil, []map[string]any{row("a")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows := prop.NewSource(c.before)
			root, err := markup.Build(page(keyedList), recordsContext(rows))
			if err != nil {
				t.Fatal(err)
			}
			old := Tree(root, nil)
			rows.Set(c.after)
			nw := Tree(root, nil)
			got, err := Apply(old, Diff(old, nw))
			if err != nil {
				t.Fatal(err)
			}
			if dump(t, got) != dump(t, nw) {
				t.Fatalf("got %s\nwant %s", dump(t, got), dump(t, nw))
			}
			if ops := Diff(got, nw); len(ops) != 0 {
				t.Fatalf("diff of the result: %+v", ops)
			}
		})
	}
}

// A NaN or ±Inf value, which JSON cannot encode, equals itself: an
// unchanged node holding one gets no update, so the revision does not
// move on an act that changed nothing. Review of #608.
func TestDiffOfAnUnencodableFloatIsEmpty(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		tree := func() *Node {
			n := nd("g", gooey.RoleProgress)
			n.Value = v
			n.Hints = map[string]any{"max": v, "label": "x"}
			return stack(n)
		}
		if ops := Diff(tree(), tree()); len(ops) != 0 {
			t.Errorf("value %v: Diff of equal trees = %+v, want no ops", v, ops)
		}
	}
	a, b := stack(nd("g", gooey.RoleProgress)), stack(nd("g", gooey.RoleProgress))
	a.Children[0].Value, b.Children[0].Value = math.NaN(), 1.0
	if ops := Diff(a, b); len(ops) != 1 || ops[0].Op != OpUpdate {
		t.Errorf("NaN to 1: ops = %+v, want one update", ops)
	}
}

// Tree leaves out a value or hint the wire cannot carry, the same values
// the gRPC binding drops, so Diff never compares one.
func TestEncodableDropsWhatJSONCannotCarry(t *testing.T) {
	for _, v := range []any{map[string]any{"v": math.NaN()}, func() {}, make(chan int)} {
		if got := encodable(v); got != nil {
			t.Errorf("encodable(%T) = %v, want nil", v, got)
		}
	}
	for _, v := range []any{"s", 1, int64(2), true, math.NaN(), []string{"Auto"}, map[string]any{"name": "a.png"}} {
		if got := encodable(v); got == nil {
			t.Errorf("encodable(%#v) = nil, want the value", v)
		}
	}
	if h := copyHints(map[string]any{"f": func() {}}); h != nil {
		t.Errorf("copyHints kept %v, want nil", h)
	}
}

// Diff tracks the child lists itself rather than applying each op to a
// copy of the tree, so it is checked against Apply over many random
// edits of a tree with nested lists: removes, inserts, reorders, moves
// between lists and role changes. Review of #608 (the per-op tree walk).
func TestDiffApplyRoundTripsRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	gen := func() *Node {
		var lists []*Node
		for l := range 3 {
			var items []*Node
			for i := range r.IntN(8) {
				id := fmt.Sprintf("k:%d", r.IntN(30))
				if slices.ContainsFunc(lists, func(x *Node) bool { return findNode(x, id) != nil }) ||
					slices.ContainsFunc(items, func(x *Node) bool { return x.ID == id }) {
					continue
				}
				n := item(id)
				if i%3 == 0 {
					n.Role = gooey.RoleGroup
					n.Children = []*Node{nd(id+"/t", gooey.RoleText)}
				}
				items = append(items, n)
			}
			lists = append(lists, list(fmt.Sprintf("l%d", l), items...))
		}
		r.Shuffle(len(lists), func(i, j int) { lists[i], lists[j] = lists[j], lists[i] })
		return stack(lists...)
	}
	for i := range 500 {
		old, new := gen(), gen()
		ops := Diff(old, new)
		got, err := Apply(old, ops)
		if err != nil {
			t.Fatalf("case %d: Apply: %v\nops: %+v", i, err, ops)
		}
		if dump(t, got) != dump(t, new) {
			t.Fatalf("case %d: round trip differs\n got %s\nwant %s\nops %+v", i, dump(t, got), dump(t, new), ops)
		}
	}
}
