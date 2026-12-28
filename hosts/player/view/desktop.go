package view

import (
	"maps"
	"slices"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/render"
)

// piece is one component's node and where it is: its place in document
// order, and the first place after its subtree.
type piece struct {
	n       *Node
	at, end int
	over    bool // it is in the overlay layer (gooey.Overlay)
	outside bool // part of it is outside what holds it
}

// covered adds what the page needs to draw root's controls over the cells
// and only there: Covered, and where a TextBox's text starts, after its
// prompt (hints.prompt, in cells). root mirrors c's tree. UI goroutine
// only.
//
// It runs for every message, so its cost is the cells of the page and not
// the pairs of its components: each component, in the order c painted
// them, claims its cells, and a control is covered where a later component
// outside it holds one of its cells at the end.
//
// bounded: it goes down only where root has a node, and root is finite.
func (d *drawer) covered(c *gooey.Composer, root *Node) {
	pieces := make(map[gooey.Component]*piece)
	at := 0
	var walk func(c gooey.Component, n *Node, clip gooey.Rect)
	walk = func(c gooey.Component, n *Node, clip gooey.Rect) {
		b := rectOf(n)
		p := &piece{n: n, at: at}
		n.Covered = drawn(n.Role) // until c is found to have painted it
		pieces[c] = p
		at++
		if _, ok := c.(gooey.Overlay); ok {
			clip = everywhere // an overlay is placed on the page, not in its parent
		}
		p.outside = both(b, clip) != b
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
					walk(ch, n.Children[k], both(b, clip))
					k++
				}
			}
		}
		p.end = at
	}
	walk(c.Root(), root, everywhere)

	cells := c.Cells()
	page := gooey.Rect{W: cells.W, H: cells.H}
	// top holds, for each cell, one more than the index in painted of the
	// last component that drew it.
	d.top = slices.Grow(d.top[:0], page.W*page.H)[:page.W*page.H]
	clear(d.top)
	painted := make([]*piece, 0, len(pieces))
	for w, over := range c.PaintOrder() {
		p := pieces[w]
		if p == nil {
			continue // not shown
		}
		p.over = over
		painted = append(painted, p)
		if _, ok := w.(gooey.CellPassthrough); ok {
			continue // it draws nothing of its own
		}
		b := both(rectOf(p.n), page)
		for y := b.Y; y < b.Y+b.H; y++ {
			row := d.top[y*page.W:][b.X : b.X+b.W]
			for x := range row {
				row[x] = int32(len(painted))
			}
		}
	}
	for i, p := range painted {
		if !drawn(p.n.Role) {
			continue
		}
		p.n.Covered = p.outside
		b := both(rectOf(p.n), page)
		for y := b.Y; y < b.Y+b.H && !p.n.Covered; y++ {
			for _, top := range d.top[y*page.W:][b.X : b.X+b.W] {
				// What p holds comes after p and is part of it, but not an
				// overlay it holds, which is lifted out of it.
				if q := int(top) - 1; q > i && (painted[q].at >= p.end || painted[q].at < p.at || painted[q].over != p.over) {
					p.n.Covered = true
					break
				}
			}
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
