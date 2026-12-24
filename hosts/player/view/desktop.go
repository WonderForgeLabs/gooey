package view

import (
	"cmp"
	"maps"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/render"
)

// layer is where a component is in the paint order: the page is 0, an
// overlay is 1 and its rank decides, and at breaks a tie. It is
// Composer's own order (gooey.Overlay), with a nested overlay staying in
// its parent's run.
type layer struct{ over, rank, at int }

func (l layer) compare(o layer) int {
	return cmp.Or(cmp.Compare(l.over, o.over), cmp.Compare(l.rank, o.rank), cmp.Compare(l.at, o.at))
}

// piece is one component's node, its place in the paint order, and the
// last place its own subtree has in document order.
type piece struct {
	n       *Node
	in      layer
	end     int
	through bool // it draws nothing of its own (gooey.CellPassthrough)
	outside bool // part of it is outside what holds it
}

// desktop adds what the page needs to draw root's controls over the cells
// and only there: Covered, and where a TextBox's text starts, after its
// prompt (hints.prompt, in cells). c is the component root mirrors. UI
// goroutine only.
func desktop(c gooey.Component, root *Node) {
	var all []piece
	at := 0
	var walk func(c gooey.Component, n *Node, in layer, clip gooey.Rect)
	walk = func(c gooey.Component, n *Node, in layer, clip gooey.Rect) {
		if in.over == 0 {
			if o, ok := c.(gooey.Overlay); ok {
				in.over = 1
				if r, ok := o.(gooey.OverlayRanker); ok {
					in.rank = max(r.OverlayRank(), gooey.OverlayRankPopup)
				}
				clip = everywhere // an overlay is placed on the page, not in its parent
			}
		}
		in.at = at
		at++
		i := len(all)
		b := rectOf(n)
		_, through := c.(gooey.CellPassthrough)
		all = append(all, piece{n: n, in: in, through: through, outside: both(b, clip) != b})
		if t, ok := c.(*components.TextBox); ok && t.Prompt != nil {
			if w := min(render.StringWidth(t.Prompt.Get()), b.W); w > 0 {
				n.Hints = maps.Clone(n.Hints)
				if n.Hints == nil {
					n.Hints = map[string]any{}
				}
				n.Hints["prompt"] = w
			}
		}
		if ct, ok := c.(gooey.Container); ok && len(n.Children) > 0 {
			// The nodes are the shown children, in order (mirror).
			k := 0
			for _, ch := range ct.ChildComponents() {
				if ch != nil && shown(ch) && k < len(n.Children) {
					walk(ch, n.Children[k], in, both(b, clip))
					k++
				}
			}
		}
		all[i].end = at
	}
	walk(c, root, layer{}, everywhere)
	for _, p := range all {
		if !drawn(p.n.Role) {
			continue
		}
		p.n.Covered = p.outside
		b := rectOf(p.n)
		for _, q := range all {
			if p.n.Covered {
				break
			}
			inside := q.in.at >= p.in.at && q.in.at < p.end && q.in.over == p.in.over
			p.n.Covered = !inside && !q.through && q.in.compare(p.in) > 0 && both(rectOf(q.n), b) != (gooey.Rect{})
		}
	}
}

// drawn reports whether the page draws elements of role itself.
func drawn(role string) bool {
	switch gooey.Role(role) {
	case gooey.RoleButton, gooey.RoleCheck, gooey.RoleChoice, gooey.RoleField, gooey.RoleProgress, gooey.RoleGroup:
		return true
	}
	return false
}

// everywhere holds any element of an app no larger than a page may ask for.
var everywhere = gooey.Rect{X: -maxCols, Y: -maxRows, W: 3 * maxCols, H: 3 * maxRows}

func rectOf(n *Node) gooey.Rect {
	return gooey.Rect{X: n.Bounds.X, Y: n.Bounds.Y, W: n.Bounds.W, H: n.Bounds.H}
}

// both is the rectangle a and b share, the zero one if they share no cell.
func both(a, b gooey.Rect) gooey.Rect {
	x, y := max(a.X, b.X), max(a.Y, b.Y)
	w, h := min(a.X+a.W, b.X+b.W)-x, min(a.Y+a.H, b.Y+b.H)-y
	if w <= 0 || h <= 0 {
		return gooey.Rect{}
	}
	return gooey.Rect{X: x, Y: y, W: w, H: h}
}
