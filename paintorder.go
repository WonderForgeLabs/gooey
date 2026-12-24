package gooey

import "iter"

// PaintOrder yields every component the Composer paints, from the back of
// the page to its front, and whether it is in the overlay layer (Overlay,
// or below one). It is the order of the last structural sync, the one the
// frame on screen was painted in, so what asks "what is in front of what"
// from outside this package has no reason to work the rule out again. A
// component that is not visible is in it too. UI goroutine only.
func (c *Composer) PaintOrder() iter.Seq2[Component, bool] {
	return func(yield func(Component, bool) bool) {
		for _, n := range c.paint {
			if !yield(n.w, n.overlay) {
				return
			}
		}
	}
}
