package gooey

import "iter"

// Subtree yields root and the components below it, in document order: a parent
// before its children, and children as ChildComponents gives them. Where skip
// returns true, that component and all below it are left out; a nil skip leaves
// out nothing. A nil component is never yielded.
//
// It ends on a tree that holds a cycle, because it enters each container once.
// Such a tree can be live: the Composer records a LayoutFault for it, and the
// app runs on. So a function that recurses over ChildComponents itself can
// take the whole process down, and TestEveryRecursiveWalkSaysWhatEndsIt asks
// for its reason.
//
// Attachments are not children, and are not yielded.
func Subtree(root Component, skip func(Component) bool) iter.Seq[Component] {
	return func(yield func(Component) bool) {
		entered := map[Component]bool{}
		// bounded: entered holds each container that was gone into.
		var walk func(w Component) bool
		walk = func(w Component) bool {
			c, ok := w.(Container)
			if w == nil || ok && entered[w] || skip != nil && skip(w) {
				return true
			}
			if ok {
				entered[w] = true
			}
			yield(w)
			if ok {
				for _, ch := range c.ChildComponents() {
					if !walk(ch) {
						return false
					}
				}
			}
			return true
		}
		walk(root)
	}
}
