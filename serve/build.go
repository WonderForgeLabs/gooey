package serve

import (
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
// and its ID; with no child it is dropped; with several it is a RoleNone
// grouping node, folded too when only one of its children makes a node.
// Only RoleNone components and the container roles (stack, grid, group)
// contribute their ChildComponents; any other role is a leaf, so a
// component's terminal-only internals are never nodes. Attachments
// (behaviours) are never nodes. A Tabs holds one RoleTab node per tab,
// named by its header and holding the tab's content. An ItemsView holds
// one RoleItem node per item of its source, each built from its template
// (the whole list, not the rows the terminal realized), with the item's
// "key" hint when it has one. A Grid child's node carries a "cell" hint,
// [row, col, rowSpan, colSpan]. A field's hints include its Validate
// behaviour's FieldHints.
func Tree(root gooey.Component, names map[gooey.Component]string) *Node {
	n, _ := treeAndTargets(root, names)
	return n
}

// treeAndTargets is Tree, plus the component behind each node ID that
// has an action.
func treeAndTargets(root gooey.Component, names map[gooey.Component]string) (*Node, map[string]actTarget) {
	w := &treeWalk{names: names, targets: map[string]actTarget{}}
	if n := w.node(root, "r"); n != nil {
		return n, w.targets
	}
	return &Node{ID: "r"}, w.targets
}

type treeWalk struct {
	names   map[gooey.Component]string
	targets map[string]actTarget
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

// build is node without the visibility check.
func (w *treeWalk) build(c gooey.Component, id string) *Node {
	if c == nil {
		return nil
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
		return &Node{ID: id, Children: nodes}
	}
	n := &Node{ID: id, Role: s.Role, Name: s.Name, Value: s.Value, States: s.States,
		Hints: copyHints(s.Hints), Style: s.Style, Actions: actionsOf(c)}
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
						n.setHint(k, v)
					}
				}
			}
		}
	}
	return n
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
		} else if n := w.node(row, it.ID+"/"+w.segment(row, 0)); n != nil {
			it.Children = []*Node{n}
		}
		out = append(out, it)
	}
	return out
}

// actionsOf lists what a client may do to c: invoke its bound command,
// or set its bound input.
func actionsOf(c gooey.Component) []Action {
	set := func(bound bool, name string) []Action {
		if !bound {
			return nil
		}
		return []Action{{Kind: ActionSet, Name: name}}
	}
	switch x := c.(type) {
	case *components.Button:
		if x.Click != nil {
			return []Action{{Kind: ActionInvoke, Name: "Click"}}
		}
	case *components.Checkbox:
		return set(x.Checked != nil, "Checked")
	case *components.Toggle:
		return set(x.Checked != nil, "Checked")
	case *components.Segmented:
		return set(x.Selected != nil, "Selected")
	case *components.Tabs:
		return set(x.Selected != nil, "Selected")
	case *components.TextBox:
		return set(x.Text != nil, "Text")
	case *components.ItemsView:
		return set(x.Selected != nil, "Selected")
	}
	return nil
}

func childrenOf(c gooey.Component) []gooey.Component {
	if ct, ok := c.(gooey.Container); ok {
		return ct.ChildComponents()
	}
	return nil
}

func copyHints(h map[string]any) map[string]any {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]any, len(h))
	for k, v := range h {
		out[k] = v
	}
	return out
}

func (n *Node) setHint(k string, v any) {
	if n.Hints == nil {
		n.Hints = map[string]any{}
	}
	n.Hints[k] = v
}
