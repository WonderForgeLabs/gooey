package render

import "testing"

func TestTextKeepsTheGroundItIsWrittenOn(t *testing.T) {
	b := NewBuffer(8, 1)
	panel := RGB(31, 78, 140)
	for x := range 8 {
		b.Set(x, 0, ' ', Style{Bg: panel})
	}
	b.SetString(1, 0, "a 世", Style{Fg: RGB(255, 255, 255)})
	b.Set(6, 0, '│', Style{})
	for x := range 8 {
		if got := b.At(x, 0).Style.Bg; got != panel {
			t.Errorf("cell %d is on %+v, want the panel", x, got)
		}
	}
	// A color of its own wins, and a blank with none still clears.
	b.SetString(1, 0, "b", Style{Bg: RGB(1, 2, 3)})
	b.Set(2, 0, ' ', Style{})
	if got := b.At(1, 0).Style.Bg; got != RGB(1, 2, 3) {
		t.Errorf("its own ground is %+v", got)
	}
	if b.At(2, 0).Style.Bg.Set {
		t.Error("a cleared cell kept the panel")
	}
	// On reversed text the ground is what is seen: its foreground.
	b.SetString(0, 0, "x", Style{Fg: RGB(9, 9, 9), Bg: panel, Reverse: true})
	b.SetString(0, 0, "y", Style{})
	if got := b.At(0, 0).Style.Bg; got != RGB(9, 9, 9) {
		t.Errorf("over reversed text the ground is %+v", got)
	}
}

// A menu writes its highlighted label reversed, then its shortcut letter
// again, underlined. The letter must differ from what is behind it.
func TestReversedInkWrittenTwiceStaysVisible(t *testing.T) {
	b := NewBuffer(6, 1)
	hot := Style{Fg: RGB(1, 2, 3), Reverse: true}
	b.SetString(0, 0, " Open ", hot)
	hot.Underline = true
	b.Set(1, 0, 'O', hot)
	if got := b.At(1, 0); got.Rune != 'O' || got.Style != hot {
		t.Errorf("the shortcut letter is %+v, want %+v", got, hot)
	}
}

// A control over a colored panel is its placeholder, on the panel.
func TestAControlOnAPanelKeepsTheGround(t *testing.T) {
	b := NewBuffer(4, 1)
	panel := RGB(1, 2, 3)
	b.Set(1, 0, ' ', Style{Bg: panel})
	b.Set(1, 0, '\x1b', Style{Fg: RGB(9, 9, 9)})
	if c := b.At(1, 0); c.Rune != '␛' || c.Style.Bg != panel {
		t.Errorf("the cell is %q on %+v", c.Rune, c.Style.Bg)
	}
}
