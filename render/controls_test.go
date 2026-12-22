package render

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// The escapes the flusher writes itself on a one-row full frame: home,
// SGR and the closing reset. Everything else in the output is cell text.
var flusherEscapes = regexp.MustCompile(`\x1b\[(H|[0-9;]*m)`)

// cellBytes is Encode's output for b with the flusher's own escapes taken
// out, so what is left is exactly the text the cells sent.
func cellBytes(t *testing.T, b *Buffer) string {
	t.Helper()
	if b.H != 1 {
		t.Fatalf("cellBytes reads a one-row buffer, got %d rows", b.H)
	}
	return flusherEscapes.ReplaceAllString(string(NewFlusher().Encode(nil, b, TrueColor)), "")
}

// controlIn names the first control character in s: a C0 control, DEL, a
// C1 control, or a byte that is not UTF-8 (a lone 0x9B is the 8-bit CSI).
func controlIn(s string) (rune, bool) {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			return rune(s[i]), true
		}
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return r, true
		}
		i += n
	}
	return 0, false
}

// A class of control characters and the placeholder each one draws as.
type controlClass struct {
	name    string
	lo, hi  rune
	picture func(r rune) rune
}

var controlClasses = []controlClass{
	{"C0", 0x00, 0x1f, func(r rune) rune { return 0x2400 + r }},
	{"DEL", 0x7f, 0x7f, func(rune) rune { return 0x2421 }},
	{"C1", 0x80, 0x9f, func(rune) rune { return utf8.RuneError }},
}

// TestControlCharactersNeverReachTheTerminal is issue #672: text drawn
// into a cell carried terminal control sequences, and the flusher wrote
// them out as they were. Every writer into a cell is checked, for every
// rune of each class: SetString, Set, SetCell with the rune, SetCell with
// a cluster that holds it, and a direct write to Cells.
func TestControlCharactersNeverReachTheTerminal(t *testing.T) {
	writers := []struct {
		name  string
		write func(b *Buffer, r rune)
		want  func(p rune) string
	}{
		{"SetString", func(b *Buffer, r rune) { b.SetString(0, 0, "a"+string(r)+"b", Style{}) },
			func(p rune) string { return "a" + string(p) + "b" }},
		{"Set", func(b *Buffer, r rune) { b.Set(0, 0, 'a', Style{}); b.Set(1, 0, r, Style{}); b.Set(2, 0, 'b', Style{}) },
			func(p rune) string { return "a" + string(p) + "b" }},
		{"SetCell", func(b *Buffer, r rune) { b.SetCell(0, 0, Cell{Rune: r}) },
			func(p rune) string { return string(p) }},
		{"SetCell cluster", func(b *Buffer, r rune) { b.SetCell(0, 0, Cell{Rune: 'e', Cluster: "e" + string(r)}) },
			func(p rune) string { return "e" + string(p) }},
		{"Cells", func(b *Buffer, r rune) { b.Cells[0] = Cell{Rune: r} },
			func(p rune) string { return string(p) }},
	}
	for _, class := range controlClasses {
		for _, w := range writers {
			for r := class.lo; r <= class.hi; r++ {
				b := NewBuffer(8, 1)
				w.write(b, r)
				out := cellBytes(t, b)
				if c, bad := controlIn(out); bad {
					t.Errorf("%s %U through %s: the output carries %U: %q",
						class.name, r, w.name, c, out)
					continue
				}
				want := w.want(class.picture(r))
				if !strings.HasPrefix(out, want) {
					t.Errorf("%s %U through %s: drew %q, want it to start %q",
						class.name, r, w.name, out, want)
				}
			}
		}
	}
}

// TestTheMeasuredPayloadsAreDrawnNotObeyed replays the five strings the
// issue measured reaching the output byte for byte. Each is now drawn as
// visible placeholders, and a terminal that reads the output shows them
// on the one row the buffer holds.
func TestTheMeasuredPayloadsAreDrawnNotObeyed(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"a\x1b]52;c;aGk=\x07b", "a␛]52;c;aGk=␇b"}, // OSC 52 clipboard write
		{"a\x1b[2Jb", "a␛[2Jb"},                    // erase the screen
		{"a\u009b2Jb", "a\ufffd2Jb"},               // C1 CSI
		{"a\x07b", "a␇b"},                          // BEL
		{"a\rb", "a␍b"},                            // CR
	} {
		b := NewBuffer(40, 1)
		b.SetString(0, 0, tc.in, Style{})
		raw := NewFlusher().Encode(nil, b, TrueColor)
		if c, bad := controlIn(flusherEscapes.ReplaceAllString(string(raw), "")); bad {
			t.Errorf("%q: the output carries %U: %q", tc.in, c, raw)
		}
		if got := strings.TrimRight(RowText(b, 0), " "); got != tc.want {
			t.Errorf("%q: the buffer reads %q, want %q", tc.in, got, tc.want)
		}
		s := NewScreen(40, 1)
		s.Write(raw)
		if got := strings.TrimRight(s.Row(0), " "); got != tc.want {
			t.Errorf("%q: a terminal shows %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestAnInvalidByteNeverReachesTheTerminal covers the 8-bit form of a C1
// control: a lone 0x9B byte is CSI to a terminal that is not decoding
// UTF-8, and is not a rune at all to one that is.
func TestAnInvalidByteNeverReachesTheTerminal(t *testing.T) {
	b := NewBuffer(8, 1)
	b.SetString(0, 0, "a\x9b2Jb", Style{})
	b.SetCell(6, 0, Cell{Rune: 'e', Cluster: "e\x9b"})
	out := cellBytes(t, b)
	if c, bad := controlIn(out); bad {
		t.Errorf("the output carries %U: %q", c, out)
	}
	if want := "a\ufffd2Jb e\ufffd"; !strings.HasPrefix(out, want) {
		t.Errorf("drew %q, want it to start %q", out, want)
	}
}

// TestAReplacedControlOccupiesItsPlaceholdersWidth: a control is drawn
// as a one-column placeholder, so every measure of the text has to count
// it as one column, or layout asks for a box narrower than its own text.
func TestAReplacedControlOccupiesItsPlaceholdersWidth(t *testing.T) {
	const s = "a\tb\x1b\u009bc"
	if got := StringWidth(s); got != 6 {
		t.Errorf("StringWidth(%q) = %d, want 6", s, got)
	}
	for _, r := range []rune{0x00, 0x1b, 0x7f, 0x9b} {
		if got := RuneWidth(r); got != 1 {
			t.Errorf("RuneWidth(%U) = %d, want 1", r, got)
		}
	}
	if got := ClipCols(s, 3); got != "a\tb" {
		t.Errorf("ClipCols(%q, 3) = %q, want %q", s, got, "a\tb")
	}
	var cols []int
	EachCluster(s, func(_ string, _, col, _ int) bool {
		cols = append(cols, col)
		return true
	})
	if want := []int{0, 1, 2, 3, 4, 5}; !equalInts(cols, want) {
		t.Errorf("EachCluster columns = %v, want %v", cols, want)
	}

	// CR LF is ONE grapheme cluster, and two placeholders: two cells.
	b := NewBuffer(6, 1)
	b.SetString(0, 0, "a\r\nb", Style{})
	if got := RowText(b, 0); got != "a␍␊b  " {
		t.Errorf("CR LF drew %q, want %q", got, "a␍␊b  ")
	}
	if got := StringWidth("a\r\nb"); got != 4 {
		t.Errorf("StringWidth(a CR LF b) = %d, want 4", got)
	}
	if x, by, bad := Displaced(b, 0); bad {
		t.Errorf("the row is displaced: cell %d moved by %d", x, by)
	}
}

// TestTheTerminalModelDropsControlsItDoesNotObey: a terminal ignores a
// C0 control it has no action for, DEL and a C1 control. The model wrote
// them into a cell, which a hosted guest's frame then sent on to the real
// terminal.
func TestTheTerminalModelDropsControlsItDoesNotObey(t *testing.T) {
	s := NewScreen(10, 1)
	s.Write([]byte("a\x00\x0e\x7f\u009bb"))
	if got := strings.TrimRight(s.Row(0), " "); got != "ab" {
		t.Errorf("the screen shows %q, want %q", got, "ab")
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
