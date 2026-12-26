// Package prop is the POC of gooey's dependency-property system.
//
// Unlike WPF's DependencyProperty (eager: Set → change callbacks fire
// immediately through the tree), this is a lazy dirty-tracking graph in
// the Slint lineage:
//
//   - Source properties hold a value. Set marks dependents dirty; it
//     computes nothing.
//   - Computed properties hold a function. Get evaluates only if dirty,
//     and *evaluation itself records dependencies*: any property read
//     during compute() adds an edge from that property to this one.
//     Re-evaluation re-records, so conditional reads (if mode { a }
//     else { b }) track exactly the branch that was taken.
//   - Invalidation propagates dirty flags up the dependent graph and
//     fires OnInvalidate hooks (the render scheduler); values are
//     recomputed on demand at frame time, so updates batch per frame
//     for free.
//
// Properties are confined to the UI goroutine; no locking.
package prop

type node struct {
	dirty      bool
	dependents map[*node]struct{}
	deps       []*node
	onInvalid  func()
}

// evalStack is the active-evaluation stack: reads record an edge to the
// computed property currently on top.
var evalStack []*node

func (n *node) recordRead() {
	if len(evalStack) == 0 {
		return
	}
	top := evalStack[len(evalStack)-1]
	if top == n {
		return
	}
	if n.dependents == nil {
		n.dependents = make(map[*node]struct{})
	}
	n.dependents[top] = struct{}{}
	top.deps = append(top.deps, n)
}

func (n *node) invalidate() {
	if n.dirty {
		return
	}
	n.dirty = true
	if n.onInvalid != nil {
		n.onInvalid()
	}
	for d := range n.dependents {
		d.invalidate()
	}
}

type Property[T any] struct {
	n       node
	value   T
	compute func() T
	evals   int
	// answer is the last-started call that answered into the property.
	answer uint64
}

// NewSource creates a settable value property.
func NewSource[T any](v T) *Property[T] {
	return &Property[T]{value: v}
}

// NewComputed creates a derived property. It starts dirty and evaluates
// on first Get.
func NewComputed[T any](f func() T) *Property[T] {
	p := &Property[T]{compute: f}
	p.n.dirty = true
	return p
}

// Get returns the current value, recomputing if dirty. Reads made
// during an enclosing computed evaluation are recorded as dependencies.
func (p *Property[T]) Get() T {
	p.n.recordRead()
	if p.compute != nil && p.n.dirty {
		// Detach from previous dependencies before re-recording.
		for _, d := range p.n.deps {
			delete(d.dependents, &p.n)
		}
		// The tail is cleared, not just the length: these are the
		// nodes this computed used to depend on, and a computed whose
		// dependency set shrinks would hold the old ones past len until
		// the slot is written again. prop has no clearToCap of its own
		// — the builtin is what that function wraps. Raised in review of
		// #456.
		//
		// AFTER compute() HAS REFILLED THE SET, which matters here more
		// than anywhere else the same reset appears: this is the one
		// site on a genuinely per-frame path — inside Get, for every
		// dirty computed, which is every paint node that repaints.
		// Every other site is a structural re-sync and can afford cap.
		// Clearing after costs cap minus len, which is zero in the
		// steady state where a component's dependency set is stable and
		// non-zero exactly when the set SHRANK — the case the clear is
		// for. Raised in review of #456.
		p.n.deps = p.n.deps[:0]
		evalStack = append(evalStack, &p.n)
		p.value = p.compute()
		// ZEROED, NOT CLEARED TO CAP, and the difference is the hot
		// path. A pop releases exactly one slot, and this one runs on
		// every computed evaluation in the process — clearing to cap
		// here would be O(depth) per pop and O(depth²) per evaluation.
		// Without it evalStack holds one *node per level of the deepest
		// chain the process ever evaluated, for its lifetime. Raised in
		// review of #456.
		evalStack[len(evalStack)-1] = nil
		evalStack = evalStack[:len(evalStack)-1]
		clear(p.n.deps[len(p.n.deps):cap(p.n.deps)])
		p.n.dirty = false
		p.evals++
	}
	return p.value
}

// Settable reports whether Set is legal: true for a source property,
// false for a computed one.
//
// It exists because "is this an lvalue?" is otherwise unanswerable from
// outside this package, and a caller that hands property handles to
// author-written markup has to answer it at LOAD time. Set panics on a
// computed (below), so without this a mutation written against a derived
// property builds cleanly and panics on the first click — a compile-time
// error turned into a runtime one, which is the opposite of the rule the
// markup layer is built on.
//
// Evals() cannot substitute: a computed the app has already Get once is
// clean and does not re-evaluate, so its eval count is indistinguishable
// from a source's.
func (p *Property[T]) Settable() bool { return p.compute == nil }

// Set assigns a source property's value and invalidates dependents.
func (p *Property[T]) Set(v T) {
	if p.compute != nil {
		panic("prop: Set on computed property")
	}
	p.value = v
	for d := range p.n.dependents {
		d.invalidate()
	}
}

// Supersede reports whether call n may write its answer to the property:
// not when a call with a higher number already did. Calls are numbered in
// the order they start, from 1, and a call may write more than once. The
// record is on the property because everything that writes to one holds the
// same handle, and it goes away with it. For markup.Target; UI goroutine
// only.
func (p *Property[T]) Supersede(n uint64) bool {
	if n < p.answer {
		return false
	}
	p.answer = n
	return true
}

// OnInvalidate registers a hook fired when this property transitions
// clean → dirty (typically the render scheduler).
func (p *Property[T]) OnInvalidate(fn func()) { p.n.onInvalid = fn }

// Evals reports how many times a computed property has evaluated —
// exposed so the POC can prove laziness.
func (p *Property[T]) Evals() int { return p.evals }

// EvalDepth reports how many computed evaluations are running on the
// graph's goroutine. A host that recovers a panic from graph work reads it
// before the work and hands it to ResetEval after the panic.
func EvalDepth() int { return len(evalStack) }

// ResetEval drops the evaluations a recovered panic left running, down to
// depth, so later reads stop recording edges to them. Call it on the
// graph's goroutine with a depth EvalDepth returned.
func ResetEval(depth int) {
	if depth < 0 || depth >= len(evalStack) {
		return
	}
	clear(evalStack[depth:])
	evalStack = evalStack[:depth]
}
