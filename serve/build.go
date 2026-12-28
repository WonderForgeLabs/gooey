package serve

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
)

// Tree walks root into its semantic tree. names maps a component to its
// markup Name (the inverse of markup.Context.Named); nil names nothing.
// Tree reads properties outside any evaluation context, so it subscribes
// to nothing. Call it on the goroutine that owns the property graph.
//
// IDs. The root is "r". A child's ID is its parent's ID, "/", and a
// segment: "n:" and the child's markup Name when it has one, else its
// index among its parent's children. Tab i of a Tabs has segment i. Item
// i of an ItemsView has segment "k:" and the key when the row has a value
// for the view's Key (ItemsView.RowKeyOK), else "i:"+i; when a key
// repeats in one list, the first row keeps it and each later row gets
// "i:"+i. A Name or key is escaped: "%" becomes "%25" and "/" becomes
// "%2F". So no two segments under one parent are equal, and a keyed row
// keeps its ID when the list reorders.
//
// Visibility. A Collapsed or Hidden component is left out, with its
// subtree. A tab's content is the exception: Tabs owns its pages'
// visibility, so every tab holds its content whichever tab is selected.
//
// Shape. A component with no role (gooey.RoleNone) is not a node of its
// own: with one child it is folded, and the child's node takes its place
// and its ID; with no child it is dropped; with several it is a grouping
// node, folded too when only one of its children makes a node. No node
// has an empty role: a grouping node, and the root of a page whose root
// makes no node (an empty or hidden root), is a "stack" with hints axis
// "vertical" and gap 0.
// Only RoleNone components and the container roles (stack, grid, group)
// contribute their ChildComponents; any other role is a leaf, so a
// component's terminal-only internals are never nodes. Attachments
// (behaviours) are never nodes. A Tabs holds one RoleTab node per tab,
// named by its header and holding the tab's content. An ItemsView holds
// one RoleItem node per item of its source, each built from its template
// (the whole list, not the rows the terminal realized), with the item's
// "key" hint when it has one. The nodes under an item carry no "set"
// action: each Tree builds the rows afresh, so a value set on a row's
// input would be lost (Validate refuses such inputs in served markup).
// A Grid child's node carries a "cell" hint, [row, col, rowSpan,
// colSpan]. A field's hints include its Validate behaviour's FieldHints.
// A Value or hint that the wire cannot carry (see encodable) is left out.
func Tree(root gooey.Component, names map[gooey.Component]string) *Node {
	n, _ := treeAndTargets(root, names)
	return n
}

// treeAndTargets is Tree, plus the component behind each node ID that
// has an action.
func treeAndTargets(root gooey.Component, names map[gooey.Component]string) (*Node, map[string]actTarget) {
	w := &treeWalk{names: names, targets: map[string]actTarget{}, met: map[gooey.Component]bool{}}
	if n := w.node(root, "r"); n != nil {
		return n, w.targets
	}
	return groupNode("r", nil), w.targets
}

// groupNode is the node of a grouping with no role of its own: a
// vertical stack with no gap.
func groupNode(id string, children []*Node) *Node {
	return &Node{ID: id, Role: gooey.RoleStack, Hints: map[string]any{"axis": "vertical", "gap": 0}, Children: children}
}

type treeWalk struct {
	names   map[gooey.Component]string
	targets map[string]actTarget
	// met holds the containers that have a node already.
	met map[gooey.Component]bool
	// inItem is set while the walk is inside an ItemsView row.
	inItem bool
}

// actTarget is what a node's actions run on: its component, and for an
// ItemsView item node, the view and the item's index.
type actTarget struct {
	node *Node
	c    gooey.Component
	item int
}

// containerRoles are the roles whose ChildComponents are their nodes'
// children.
var containerRoles = map[gooey.Role]bool{
	gooey.RoleStack: true, gooey.RoleGrid: true, gooey.RoleGroup: true,
}

// fieldHinter is a behaviour that gives its host field client-side
// validation hints (markup.Validate).
type fieldHinter interface{ FieldHints() map[string]any }

func (w *treeWalk) node(c gooey.Component, id string) *Node {
	if c == nil || !visible(c) {
		return nil
	}
	return w.build(c, id)
}

// build is node without the visibility check. A container that is in the tree
// twice has one node, the first: the Composer paints it once, too.
//
// bounded: met holds each container that was gone into.
func (w *treeWalk) build(c gooey.Component, id string) *Node {
	if c == nil || w.met[c] {
		return nil
	}
	if _, ok := c.(gooey.Container); ok {
		w.met[c] = true
	}
	s := gooey.SemanticsOf(c)
	if s.Role == gooey.RoleNone {
		kids := childrenOf(c)
		if len(kids) == 1 {
			return w.node(kids[0], id)
		}
		nodes := w.children(id, kids, nil)
		switch len(nodes) {
		case 0:
			return nil
		case 1:
			return nodes[0]
		}
		return groupNode(id, nodes)
	}
	n := &Node{ID: id, Role: s.Role, Name: s.Name, Value: encodable(s.Value), States: s.States,
		Hints: copyHints(s.Hints), Style: styleToken(c, s), Actions: w.actions(c)}
	if n.Actions != nil {
		w.targets[id] = actTarget{node: n, c: c, item: -1}
	}
	switch x := c.(type) {
	case *components.Tabs:
		n.Children = w.tabs(x, id)
	case *components.ItemsView:
		n.Children = w.items(x, id)
	case *components.Grid:
		n.Children = w.children(id, x.Children, x)
	default:
		if containerRoles[s.Role] {
			n.Children = w.children(id, childrenOf(c), nil)
		}
	}
	if s.Role == gooey.RoleField {
		if a, ok := c.(gooey.Attacher); ok {
			for _, x := range a.Attachments() {
				if fh, ok := x.(fieldHinter); ok {
					for k, v := range fh.FieldHints() {
						if v = encodable(v); v != nil {
							n.setHint(k, v)
						}
					}
				}
			}
		}
	}
	return n
}

// styleToken is the style token of c: what its Semantics says, else the
// name of the style its markup gave it. A name that is no token is the
// host's own, and means nothing to a client.
func styleToken(c gooey.Component, s gooey.Semantics) string {
	name := s.Style
	if l := gooey.LayoutOf(c); name == "" && l != nil {
		name = l.StyleName()
	}
	if !slices.Contains(gooey.StyleTokens(), name) {
		return ""
	}
	return name
}

// children builds the nodes of kids, the children of the node id. grid,
// when not nil, is their Grid, and each node gets its cell hint.
func (w *treeWalk) children(id string, kids []gooey.Component, grid *components.Grid) []*Node {
	var out []*Node
	for i, k := range kids {
		n := w.node(k, id+"/"+w.segment(k, i))
		if n == nil {
			continue
		}
		if grid != nil {
			r, c, rs, cs := grid.Cell(k)
			n.setHint("cell", []int{r, c, rs, cs})
		}
		out = append(out, n)
	}
	return out
}

func (w *treeWalk) segment(c gooey.Component, i int) string {
	if name := w.names[c]; name != "" {
		return "n:" + esc(name)
	}
	return strconv.Itoa(i)
}

// esc keeps a Name or key from looking like a path: it percent-encodes
// "%" and "/".
func esc(s string) string {
	return strings.NewReplacer("%", "%25", "/", "%2F").Replace(s)
}

// visible reports whether c is Visible, reading a bound Visibility from
// its source.
func visible(c gooey.Component) bool {
	l := gooey.LayoutOf(c)
	if l == nil {
		return true
	}
	if src := l.VisibilitySource(); src != nil {
		return src() == gooey.Visible
	}
	return l.Visibility == gooey.Visible
}

func (w *treeWalk) tabs(t *components.Tabs, id string) []*Node {
	sel := t.Index()
	var out []*Node
	for i, it := range t.Items {
		tid := id + "/" + strconv.Itoa(i)
		tab := &Node{ID: tid, Role: gooey.RoleTab, States: gooey.States{Selected: i == sel}}
		if it.Header != nil {
			tab.Name = it.Header.Get()
		}
		if n := w.build(it.Content, tid+"/"+w.segment(it.Content, 0)); n != nil {
			tab.Children = []*Node{n}
		}
		out = append(out, tab)
	}
	return out
}

func (w *treeWalk) items(v *components.ItemsView, id string) []*Node {
	if v.Items == nil {
		return nil
	}
	src := v.Items.Get()
	if src == nil {
		return nil
	}
	sel := -1
	if v.Selected != nil {
		sel = v.Selected.Get()
	}
	var out []*Node
	seen := map[string]bool{}
	for i := range src.Len() {
		seg := "i:" + strconv.Itoa(i)
		key, keyed := v.RowKeyOK(i)
		if keyed && !seen[key] {
			seen[key] = true
			seg = "k:" + esc(key)
		}
		it := &Node{ID: id + "/" + seg, Role: gooey.RoleItem, States: gooey.States{Selected: i == sel}}
		if keyed {
			it.setHint("key", key)
		}
		if v.Activate != nil {
			it.Actions = []Action{{Kind: ActionInvoke, Name: "Activate"}}
			w.targets[it.ID] = actTarget{node: it, c: v, item: i}
		}
		row, err := v.BuildItem(i)
		if err != nil {
			it.States.Invalid = err.Error()
		} else {
			outer := w.inItem
			w.inItem = true
			if n := w.node(row, it.ID+"/"+w.segment(row, 0)); n != nil {
				it.Children = []*Node{n}
			}
			w.inItem = outer
		}
		out = append(out, it)
	}
	return out
}

// actions is actionsOf(c), less its "set" actions inside a row.
func (w *treeWalk) actions(c gooey.Component) []Action {
	as := actionsOf(c)
	if !w.inItem {
		return as
	}
	var out []Action
	for _, a := range as {
		if a.Kind != ActionSet {
			out = append(out, a)
		}
	}
	return out
}

// input is one input a client may set: its markup element, the
// attribute (and action name) that holds its value, and bound, which
// reports whether c is that input and whether its value is bound.
type input struct {
	element, attr string
	bound         func(c gooey.Component) (is, bound bool)
}

// inputs is every input a client may set. actionsOf gives a bound one a
// "set" action, and Validate refuses each one that carries its attr
// inside an ItemTemplate, so the two cannot disagree. The attrs are
// binding-only in the markup catalog, so an input carries its attr
// exactly when its value is bound.
var inputs = []input{
	{"Checkbox", "Checked", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.Checkbox)
		return ok, ok && x.Checked != nil
	}},
	{"Toggle", "Checked", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.Toggle)
		return ok, ok && x.Checked != nil
	}},
	{"Segmented", "Selected", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.Segmented)
		return ok, ok && x.Selected != nil
	}},
	{"Tabs", "Selected", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.Tabs)
		return ok, ok && x.Selected != nil
	}},
	{"TextBox", "Text", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.TextBox)
		return ok, ok && x.Text != nil
	}},
	{"ItemsView", "Selected", func(c gooey.Component) (bool, bool) {
		x, ok := c.(*components.ItemsView)
		return ok, ok && x.Selected != nil
	}},
}

// actionsOf lists what a client may do to c: invoke its bound command,
// or set its bound input.
func actionsOf(c gooey.Component) []Action {
	if x, ok := c.(*components.Button); ok {
		if x.Click != nil {
			return []Action{{Kind: ActionInvoke, Name: "Click"}}
		}
		return nil
	}
	for _, in := range inputs {
		if is, bound := in.bound(c); is {
			if !bound {
				return nil
			}
			return []Action{{Kind: ActionSet, Name: in.attr}}
		}
	}
	return nil
}

func childrenOf(c gooey.Component) []gooey.Component {
	if ct, ok := c.(gooey.Container); ok {
		return ct.ChildComponents()
	}
	return nil
}

// copyHints copies h, less the hints the wire cannot carry (encodable).
func copyHints(h map[string]any) map[string]any {
	out := make(map[string]any, len(h))
	for k, v := range h {
		if v = encodable(v); v != nil {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// encodable returns v, or nil when the wire cannot carry it: a value
// that is not a string, int, int64, bool or float64 and does not marshal
// to JSON (a map holding a NaN, a func, a chan). The gRPC binding drops
// such a value too. Diff compares values by their JSON, so one left in
// the tree would look changed on every diff and move the revision on
// every act. A float64 is a scalar on the wire, NaN and ±Inf included,
// and sameJSON compares it as one.
func encodable(v any) any {
	switch v.(type) {
	case nil, string, int, int64, bool, float64:
		return v
	}
	if _, err := json.Marshal(v); err != nil {
		return nil
	}
	return v
}

func (n *Node) setHint(k string, v any) {
	if n.Hints == nil {
		n.Hints = map[string]any{}
	}
	n.Hints[k] = v
}
