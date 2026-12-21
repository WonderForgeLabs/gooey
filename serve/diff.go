package serve

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/WonderForgeLabs/gooey"
)

// Op is one step of a tree diff. Apply is the reference reader and
// clients mirror it.
//
//   - "insert" adds Node (with its subtree) as child Index of Parent.
//     An insert with an empty Parent sets the root of an empty tree.
//   - "remove" deletes the node ID and its subtree.
//   - "move" takes the node ID, with its subtree, out of its parent and
//     puts it at Index among Parent's other children.
//   - "update" sets the fields named in Fields on the node ID. The keys
//     are name, value, states, hints, actions and style; a key present
//     replaces that field whole.
type Op struct {
	Op     string
	ID     string
	Parent string
	Index  int
	Node   *Node
	Fields map[string]any
}

// The op kinds.
const (
	OpInsert = "insert"
	OpRemove = "remove"
	OpMove   = "move"
	OpUpdate = "update"
)

// Diff returns the ops that turn old into new. Nodes match by ID. A node
// whose role changed, or whose parent was removed or replaced, is removed
// and inserted again with its subtree. The ops come in this order:
// removes; then moves and inserts, parent first and by index; then
// updates. Either tree may be nil.
//
// Diff costs O(n) map work plus, per move or insert, the length of the
// one child list it changes: it tracks the child lists as the ops would
// leave them rather than applying each op to a copy of the tree.
//
// The nodes in the ops share their Value and Hints values with new (and
// with each other); treat them as read-only. Diff does not change old or
// new.
func Diff(old, new *Node) []Op {
	var ops []Op
	if old == nil || new == nil || old.ID != new.ID || old.Role != new.Role {
		if old != nil {
			ops = append(ops, Op{Op: OpRemove, ID: old.ID})
		}
		if new != nil {
			ops = append(ops, Op{Op: OpInsert, Node: cloneNode(new)})
		}
		return ops
	}

	oldParent, newParent := parents(old), parents(new)
	oldNodes, newNodes := index(old), index(new)
	// keep holds the ids that survive in place: in both trees with one
	// role, and with a surviving parent on each side.
	keep := map[string]bool{}
	for id, o := range oldNodes {
		if n, ok := newNodes[id]; ok && n.Role == o.Role {
			keep[id] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for id := range keep {
			if id == old.ID {
				continue
			}
			if !keep[oldParent[id]] || !keep[newParent[id]] {
				delete(keep, id)
				changed = true
			}
		}
	}

	// kids holds each kept node's child ids as the ops emitted so far
	// leave them, and at, each kept node's parent there. Only kept
	// nodes are ever a move's or an insert's parent, and a kept node
	// only ever sits under a kept parent.
	kids := map[string][]string{}
	at := map[string]string{}
	walk(old, func(n *Node) {
		if !keep[n.ID] {
			return
		}
		ids := make([]string, len(n.Children))
		for i, c := range n.Children {
			ids[i] = c.ID
			at[c.ID] = n.ID
		}
		kids[n.ID] = ids
	})
	unlink := func(id string) {
		p := at[id]
		i := slices.Index(kids[p], id)
		kids[p] = slices.Delete(kids[p], i, i+1)
		delete(at, id)
	}
	link := func(id, p string, i int) {
		kids[p] = slices.Insert(kids[p], i, id)
		at[id] = p
	}

	walk(old, func(n *Node) {
		if !keep[n.ID] && keep[oldParent[n.ID]] {
			ops = append(ops, Op{Op: OpRemove, ID: n.ID})
			unlink(n.ID)
		}
	})
	newIndex := map[string]int{}
	walk(new, func(n *Node) {
		for i, c := range n.Children {
			newIndex[c.ID] = i
		}
	})
	walk(new, func(n *Node) {
		p := newParent[n.ID]
		if n.ID == new.ID || !keep[p] {
			return
		}
		i := newIndex[n.ID]
		if !keep[n.ID] {
			ops = append(ops, Op{Op: OpInsert, Parent: p, Index: i, Node: cloneNode(n)})
			link(n.ID, p, i)
			return
		}
		if at[n.ID] == p && i < len(kids[p]) && kids[p][i] == n.ID {
			return
		}
		ops = append(ops, Op{Op: OpMove, ID: n.ID, Parent: p, Index: i})
		unlink(n.ID)
		link(n.ID, p, i)
	})
	walk(new, func(n *Node) {
		if !keep[n.ID] {
			return
		}
		if f := changedFields(oldNodes[n.ID], n); len(f) > 0 {
			ops = append(ops, Op{Op: OpUpdate, ID: n.ID, Fields: f})
		}
	})
	return ops
}

// Apply returns the tree that results from ops applied to tree. It never
// changes tree. It is strict: an op that names an unknown id or parent,
// inserts an id that already exists, puts a node at an index out of range,
// moves a node into its own subtree or names an unknown or mistyped
// update field is an error.
//
// Apply costs O(n) per op, so O(n^2) for a large reorder; that is
// acceptable for UI trees. The result shares Value and Hints values with
// tree and the ops; treat them as read-only.
func Apply(tree *Node, ops []Op) (*Node, error) {
	out := cloneNode(tree)
	for i, o := range ops {
		var err error
		if out, err = applyOp(out, o); err != nil {
			return nil, fmt.Errorf("op %d (%s %q): %w", i, o.Op, o.ID, err)
		}
	}
	return out, nil
}

// applyOp applies o to root in place and returns the root. Its callers
// pass a tree they own.
func applyOp(root *Node, o Op) (*Node, error) {
	switch o.Op {
	case OpInsert:
		if o.Node == nil {
			return root, fmt.Errorf("insert has no node")
		}
		have := map[string]bool{}
		if root != nil {
			walk(root, func(n *Node) { have[n.ID] = true })
		}
		var dup string
		walk(o.Node, func(n *Node) {
			if have[n.ID] {
				dup = n.ID
			}
			have[n.ID] = true
		})
		if dup != "" {
			return root, fmt.Errorf("id %q already exists", dup)
		}
		if o.Parent == "" {
			if root != nil {
				return root, fmt.Errorf("the tree already has a root")
			}
			if o.Index != 0 {
				return root, fmt.Errorf("index %d with no parent", o.Index)
			}
			return cloneNode(o.Node), nil
		}
		p, _, _ := locate(root, o.Parent)
		if p == nil {
			return root, fmt.Errorf("unknown parent %q", o.Parent)
		}
		if o.Index < 0 || o.Index > len(p.Children) {
			return root, fmt.Errorf("index %d out of range", o.Index)
		}
		p.Children = slices.Insert(p.Children, o.Index, cloneNode(o.Node))
	case OpRemove:
		n, p, at := locate(root, o.ID)
		if n == nil {
			return root, fmt.Errorf("unknown id")
		}
		if p == nil {
			return nil, nil
		}
		p.Children = deleteAt(p.Children, at)
	case OpMove:
		n, p, at := locate(root, o.ID)
		if n == nil {
			return root, fmt.Errorf("unknown id")
		}
		if p == nil {
			return root, fmt.Errorf("the root cannot move")
		}
		np, _, _ := locate(root, o.Parent)
		if np == nil {
			return root, fmt.Errorf("unknown parent %q", o.Parent)
		}
		if inside, _, _ := locate(n, o.Parent); inside != nil {
			return root, fmt.Errorf("cannot move into its own subtree")
		}
		p.Children = deleteAt(p.Children, at)
		if o.Index < 0 || o.Index > len(np.Children) {
			p.Children = slices.Insert(p.Children, at, n)
			return root, fmt.Errorf("index %d out of range", o.Index)
		}
		np.Children = slices.Insert(np.Children, o.Index, n)
	case OpUpdate:
		n, _, _ := locate(root, o.ID)
		if n == nil {
			return root, fmt.Errorf("unknown id")
		}
		next := *n
		for k, v := range o.Fields {
			if err := setField(&next, k, v); err != nil {
				return root, err
			}
		}
		*n = next
	default:
		return root, fmt.Errorf("unknown op")
	}
	return root, nil
}

// deleteAt removes element at; a list left empty is nil, the shape of a
// leaf.
func deleteAt(kids []*Node, at int) []*Node {
	kids = slices.Delete(kids, at, at+1)
	if len(kids) == 0 {
		return nil
	}
	return kids
}

func setField(n *Node, key string, v any) error {
	bad := func() error { return fmt.Errorf("field %q has type %T", key, v) }
	switch key {
	case "name":
		s, ok := v.(string)
		if !ok {
			return bad()
		}
		n.Name = s
	case "value":
		n.Value = v
	case "states":
		s, ok := v.(gooey.States)
		if !ok {
			return bad()
		}
		n.States = s
	case "hints":
		if v == nil {
			n.Hints = nil
			return nil
		}
		h, ok := v.(map[string]any)
		if !ok {
			return bad()
		}
		n.Hints = cloneHints(h)
	case "actions":
		if v == nil {
			n.Actions = nil
			return nil
		}
		a, ok := v.([]Action)
		if !ok {
			return bad()
		}
		n.Actions = cloneActions(a)
	case "style":
		s, ok := v.(string)
		if !ok {
			return bad()
		}
		n.Style = s
	default:
		return fmt.Errorf("unknown field %q", key)
	}
	return nil
}

func changedFields(o, n *Node) map[string]any {
	f := map[string]any{}
	if o.Name != n.Name {
		f["name"] = n.Name
	}
	if !sameJSON(o.Value, n.Value) {
		f["value"] = n.Value
	}
	if o.States != n.States {
		f["states"] = n.States
	}
	if !sameHints(o.Hints, n.Hints) {
		f["hints"] = cloneHints(n.Hints)
	}
	if !sameJSON(o.Actions, n.Actions) {
		f["actions"] = cloneActions(n.Actions)
	}
	if o.Style != n.Style {
		f["style"] = n.Style
	}
	return f
}

// sameJSON compares two values by their canonical JSON; encoding/json
// sorts map keys. A float64 is compared as a number, so a NaN or ±Inf
// value, which JSON cannot encode, equals itself. Any other value that
// does not marshal is never equal; Tree leaves none in a node
// (encodable).
func sameJSON(a, b any) bool {
	if x, ok := a.(float64); ok {
		y, ok := b.(float64)
		return ok && (x == y || math.IsNaN(x) && math.IsNaN(y))
	}
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// sameHints compares two hint maps key by key with sameJSON, so one
// float64 hint that JSON cannot encode does not make the whole map
// differ.
func sameHints(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, x := range a {
		y, ok := b[k]
		if !ok || !sameJSON(x, y) {
			return false
		}
	}
	return true
}

func walk(n *Node, f func(*Node)) {
	f(n)
	for _, c := range n.Children {
		walk(c, f)
	}
}

func index(root *Node) map[string]*Node {
	m := map[string]*Node{}
	walk(root, func(n *Node) { m[n.ID] = n })
	return m
}

func parents(root *Node) map[string]string {
	m := map[string]string{}
	walk(root, func(n *Node) {
		for _, c := range n.Children {
			m[c.ID] = n.ID
		}
	})
	return m
}

// locate finds the node id under root, with its parent and its index in
// the parent's children.
func locate(root *Node, id string) (n, parent *Node, at int) {
	if root == nil {
		return nil, nil, 0
	}
	if root.ID == id {
		return root, nil, 0
	}
	for i, c := range root.Children {
		if f, p, j := locate(c, id); f != nil {
			if p == nil {
				return f, root, i
			}
			return f, p, j
		}
	}
	return nil, nil, 0
}

func cloneNode(n *Node) *Node {
	if n == nil {
		return nil
	}
	c := *n
	c.Hints = cloneHints(n.Hints)
	c.Actions = cloneActions(n.Actions)
	if n.Children != nil {
		c.Children = make([]*Node, len(n.Children))
		for i, k := range n.Children {
			c.Children[i] = cloneNode(k)
		}
	}
	return &c
}

func cloneHints(h map[string]any) map[string]any {
	if h == nil {
		return nil
	}
	return maps.Clone(h)
}

func cloneActions(a []Action) []Action {
	if a == nil {
		return nil
	}
	return slices.Clone(a)
}
