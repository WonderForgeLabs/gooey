package render

import (
	"math"
	"testing"
)

// The stamps are compared by order, so an old one must stay old however
// many repaints a long-running page has made.
func TestAnOldWriteStaysOldAfterManyRepaints(t *testing.T) {
	b := NewBuffer(2, 1)
	b.TrackWrites()
	b.seq = math.MaxUint32 - 1
	b.Tick()
	b.Set(0, 0, 'a', Style{})
	for i := 0; i < 3; i++ {
		b.Tick()
		if b.WrittenThisTick(0, 0) {
			t.Fatalf("at %d the old cell reads as written now", b.seq)
		}
	}
	b.Set(1, 0, 'b', Style{})
	if !b.WrittenThisTick(1, 0) {
		t.Error("the new cell does not read as written")
	}
}
