package gooey

import (
	"testing"

	"github.com/WonderForgeLabs/gooey/input"
)

// PointerSparse and InputStateWatcher, the two core seams actionable
// toasts (#624) need. docs/specs/2026-12-21-actionable-toasts.md.

// sparseBox is an overlay whose subtree is PointerSparse: it paints
// over the page, and only its children that take the pointer are hit.
type sparseBox struct{ twoKids }

func (s *sparseBox) OverlaysPage()  {}
func (s *sparseBox) PointerSparse() {}

// pressStripe is a stripe that takes the pointer.
type pressStripe struct {
	stripe
	presses int
}

func (p *pressStripe) HandleMouse(ev input.MouseEvent) bool {
	if ev.Kind == input.MousePress {
		p.presses++
	}
	return true
}

// focusStripe takes the pointer by accepting focus, not by handling mice.
type focusStripe struct {
	stripe
	FocusState
}

func (f *focusStripe) AcceptsFocus() bool { return true }

// A PointerSparse overlay is hit only where a descendant takes the
// pointer. Its painted, inert parts pass the press to the page beneath —
// which is what makes a toast's text no longer cover a button (#481).
func TestAPointerSparseSubtreeIsHitOnlyWhereSomethingTakesThePointer(t *testing.T) {
	page := &pressStripe{stripe: stripe{ch: 'P'}}
	inert := &stripe{ch: 'I'}
	takes := &pressStripe{stripe: stripe{ch: 'B'}}
	focusable := &focusStripe{stripe: stripe{ch: 'F'}}

	for _, tc := range []struct {
		name string
		kid  Component
		want Component
	}{
		{"an inert child passes the press through", inert, page},
		{"a mouse handler inside takes it", takes, takes},
		{"a focusable inside takes it", focusable, focusable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			over := &sparseBox{twoKids{kids: []Component{tc.kid}}}
			root := &twoKids{kids: []Component{page, over}}
			c := NewComposer(root, 12, 3)
			t.Cleanup(c.Close)
			c.Frame()
			if hit := c.Focus().HitTest(0, 0); hit != tc.want {
				t.Fatalf("HitTest returned %T, want %T", hit, tc.want)
			}
		})
	}

	// The same overlay WITHOUT the marker keeps today's rule: whatever
	// it paints takes the press. The marker is what changed, not overlays.
	over := &overlayBox{twoKids{kids: []Component{inert}}}
	root := &twoKids{kids: []Component{page, over}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	if hit := c.Focus().HitTest(0, 0); hit != Component(inert) {
		t.Fatalf("an unmarked overlay's inert child was not hit (got %T); PointerSparse leaked", hit)
	}

	// And the press itself lands on the page through the inert child.
	page.presses = 0
	sparse := &sparseBox{twoKids{kids: []Component{inert}}}
	root = &twoKids{kids: []Component{page, sparse}}
	c2 := NewComposer(root, 12, 3)
	t.Cleanup(c2.Close)
	c2.Frame()
	c2.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 1, Y: 1})
	if page.presses != 1 {
		t.Fatalf("the page beneath got %d presses through a sparse overlay, want 1", page.presses)
	}
}

type overlayBox struct{ twoKids }

func (o *overlayBox) OverlaysPage() {}

// stateWatcher counts InputStateChanged calls.
type stateWatcher struct {
	stripe
	calls int
}

func (s *stateWatcher) InputStateChanged() { s.calls++ }

// An InputStateWatcher is told when focus moves and when the pointer
// reaches a new cell — and not when the pointer moves within a cell or
// focus is set to what already holds it.
func TestAnInputStateWatcherIsToldOfFocusAndPointerMoves(t *testing.T) {
	a := &focusStripe{stripe: stripe{ch: 'a'}}
	b := &focusStripe{stripe: stripe{ch: 'b'}}
	w := &stateWatcher{stripe: stripe{ch: 'w'}}
	root := &twoKids{kids: []Component{a, b, w}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	m := c.Focus()

	before := w.calls
	m.SetFocus(b)
	if w.calls != before+1 {
		t.Fatalf("a focus move told the watcher %d times, want once", w.calls-before)
	}
	before = w.calls
	m.SetFocus(b)
	if w.calls != before {
		t.Fatal("setting focus to the focused component told the watcher")
	}
	before = w.calls
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: 3, Y: 1})
	if w.calls != before+1 {
		t.Fatalf("a pointer move to a new cell told the watcher %d times, want once", w.calls-before)
	}
	before = w.calls
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: 3, Y: 1})
	if w.calls != before {
		t.Fatal("a pointer move within the same cell told the watcher")
	}
}

// Within is the exported form of the containment question the manager
// already asks for frozen subtrees.
func TestWithinAnswersContainment(t *testing.T) {
	inner := &stripe{ch: 'i'}
	box := &twoKids{kids: []Component{inner}}
	other := &stripe{ch: 'o'}
	root := &twoKids{kids: []Component{box, other}}
	m := NewFocusManager(root)
	if !m.Within(box, inner) || !m.Within(box, box) || m.Within(box, other) || m.Within(box, nil) {
		t.Fatal("Within answered containment wrongly")
	}
}
