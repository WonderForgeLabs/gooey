package gooey

import (
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey/term"
)

// lateProbe asks for a late arrange as often as asks says, logs each call,
// and can panic in its own Arrange after it has asked.
type lateProbe struct {
	Base
	name  string
	asks  int
	panic bool
	log   *[]string
	next  *lateProbe
}

func (p *lateProbe) Measure(a Size) Size { return a }
func (p *lateProbe) Render(*Frame)       {}
func (p *lateProbe) Arrange(b Rect) {
	p.Base.Arrange(b)
	for range p.asks {
		DeferArrange(p)
	}
	if p.panic {
		panic("arrange")
	}
}
func (p *lateProbe) ArrangeLate() {
	*p.log = append(*p.log, p.name)
	if p.next != nil {
		DeferArrange(p.next)
	}
}

// TestALateArrangerRunsOncePerPass covers the queue: asking twice is asking
// once, a late arranger can add another, and the next pass starts empty.
func TestALateArrangerRunsOncePerPass(t *testing.T) {
	var log []string
	p := &lateProbe{name: "a", asks: 2, log: &log}
	p.next = &lateProbe{name: "b", log: &log}
	for range 2 {
		Compose(p, term.Caps{Cols: 4, Rows: 1}, nil)
	}
	if want := []string{"a", "b", "a", "b"}; !slices.Equal(log, want) {
		t.Errorf("two passes ran %q, want %q", log, want)
	}
}

// TestARecoveredPanicLeavesNoLateArranger: serve closes the session that
// panicked and keeps the others, so the next pass can be another tree's.
func TestARecoveredPanicLeavesNoLateArranger(t *testing.T) {
	var log []string
	func() {
		defer func() { _ = recover() }()
		Compose(&lateProbe{name: "dead", asks: 1, panic: true, log: &log}, term.Caps{Cols: 4, Rows: 1}, nil)
	}()
	Compose(&lateProbe{name: "live", asks: 1, log: &log}, term.Caps{Cols: 4, Rows: 1}, nil)
	if want := []string{"live"}; !slices.Equal(log, want) {
		t.Errorf("the pass after a recovered panic ran %q, want %q", log, want)
	}
}
