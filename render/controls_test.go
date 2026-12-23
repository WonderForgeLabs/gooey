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
		// One cell and no Continuation beside it, so the cell has one
		// column: the placeholder does not fit, and only "e" is drawn.
		{"Cells cluster", func(b *Buffer, r rune) { b.Cells[0] = Cell{Rune: 'e', Cluster: "e" + string(r)} },
			func(rune) string { return "e " }},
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
				// The row drew in exactly the buffer's columns, so no
				// cell after the control moved.
				if got := StringWidth(out); got != b.W {
					t.Errorf("%s %U through %s: drew %d columns for %d cells: %q",
						class.name, r, w.name, got, b.W, out)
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

// TestTheTerminalModelDropsControlsItDoesNotObey: for a C0 control other
// than the ones Screen.put obeys, DEL or a C1 control, this model has no
// action for it, and draws nothing rather than its placeholder.
func TestTheTerminalModelDropsControlsItDoesNotObey(t *testing.T) {
	s := NewScreen(10, 1)
	s.Write([]byte("a\x00\x0e\x7f\u009bb"))
	if got := strings.TrimRight(s.Row(0), " "); got != "ab" {
		t.Errorf("the screen shows %q, want %q", got, "ab")
	}
}

// TestACellNeverDrawsWiderThanItsColumns: a cluster that holds controls
// is wider once each control is its placeholder. The cell still draws
// in the columns the buffer gives it, or every cell after it moves.
func TestACellNeverDrawsWiderThanItsColumns(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(b *Buffer)
		want  string
	}{
		// SetCell places a cell of at most two columns, so it keeps the
		// first two columns of the placeholders.
		{"SetCell, two controls", func(b *Buffer) {
			b.SetCell(0, 0, Cell{Rune: 'e', Cluster: "e\x1b\x1b"})
		}, "e␛"},
		{"SetCell, three controls", func(b *Buffer) {
			b.SetCell(0, 0, Cell{Rune: 'e', Cluster: "e\x1b\x07\x1b"})
		}, "e␛"},
		// A direct write has the columns the buffer gives it: one, or two
		// when a Continuation follows.
		{"Cells, one column", func(b *Buffer) {
			b.Cells[0] = Cell{Rune: 'e', Cluster: "e\x1b\x1b"}
		}, "e"},
		{"Cells, two columns", func(b *Buffer) {
			b.Cells[0] = Cell{Rune: 'e', Cluster: "e\x1b\x1b"}
			b.Cells[1] = Cell{Rune: Continuation}
		}, "e␛"},
		{"Cells, two columns, one drawn", func(b *Buffer) {
			b.Cells[0] = Cell{Rune: '世', Cluster: "世\x1b"}
			b.Cells[1] = Cell{Rune: Continuation}
		}, "世"},
		// Nothing of the cluster fits in one column: U+FFFD, which is.
		{"Cells, nothing fits", func(b *Buffer) {
			b.Cells[0] = Cell{Rune: '世', Cluster: "世\x1b"}
		}, "�"},
	} {
		b := NewBuffer(8, 1)
		tc.write(b)
		b.Cells[7] = Cell{Rune: 'z'}
		out := cellBytes(t, b)
		if c, bad := controlIn(out); bad {
			t.Errorf("%s: the output carries %U: %q", tc.name, c, out)
		}
		if !strings.HasPrefix(out, tc.want) {
			t.Errorf("%s: drew %q, want it to start %q", tc.name, out, tc.want)
		}
		if got := StringWidth(out); got != b.W || !strings.HasSuffix(out, "z") {
			t.Errorf("%s: drew %d columns for %d cells, last cell not at the "+
				"end: %q", tc.name, got, b.W, out)
		}
		if x, by, bad := Displaced(b, 0); bad && strings.HasPrefix(tc.name, "SetCell") {
			t.Errorf("%s: the buffer is displaced: cell %d moved by %d", tc.name, x, by)
		}
	}
}

// diffEscapes are the escapes the incremental path writes itself: CUP,
// SGR and the closing reset.
var diffEscapes = regexp.MustCompile(`\x1b\[([0-9;]*H|[0-9;]*m)`)

// TestTheDiffPathSendsNoControl: the incremental path writes only the
// changed cells, through the same emitter, after a cursor move of its own.
func TestTheDiffPathSendsNoControl(t *testing.T) {
	for _, class := range controlClasses {
		for r := class.lo; r <= class.hi; r++ {
			b := NewBuffer(8, 2)
			f := NewFlusher()
			f.Encode(nil, b, TrueColor)
			b.SetString(1, 0, "a"+string(r)+"b", Style{})
			b.Cells[b.W+2] = Cell{Rune: r}
			b.Cells[b.W+4] = Cell{Rune: 'e', Cluster: "e" + string(r)}
			raw := f.Encode(nil, b, TrueColor)
			if f.WasFull() {
				t.Fatalf("%U: the second Encode was a full frame", r)
			}
			out := diffEscapes.ReplaceAllString(string(raw), "")
			if c, bad := controlIn(out); bad {
				t.Errorf("%s %U: the diff carries %U: %q", class.name, r, c, raw)
			}
			p := string(class.picture(r))
			if want := "a" + p + "b"; !strings.Contains(out, want) {
				t.Errorf("%s %U: the diff %q does not draw %q", class.name, r, out, want)
			}
			if strings.Count(out, p) != 2 {
				t.Errorf("%s %U: the diff %q draws %q %d times, want 2 (SetString "+
					"and the direct rune; the direct cluster has no room for it)",
					class.name, r, out, p, strings.Count(out, p))
			}
		}
	}
}

// TestEmittingACellAllocatesNothing: emitter.run is on every flush, for
// every changed cell, so a cell with no control costs no allocation.
func TestEmittingACellAllocatesNothing(t *testing.T) {
	b := NewBuffer(16, 1)
	b.SetString(0, 0, "ab é世 🇯🇵 x", Style{})
	e := emitter{styleSet: true}
	dst := make([]byte, 0, 256)
	if n := testing.AllocsPerRun(100, func() {
		dst = e.run(dst[:0], b, 0, b.W, 0, TrueColor)
	}); n != 0 {
		t.Errorf("emitter.run allocated %v times per row", n)
	}
}

// TestExpandTabs: TAB moves to the next stop, counted in COLUMNS from the
// start of the line, and a CR that ends a line is dropped. Every other
// control, a CR inside a line included, is left for the cell plane to
// draw as its placeholder.
func TestExpandTabs(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"\tx", "        x"},
		{"a\tb", "a       b"},
		{"abcdefgh\tx", "abcdefgh        x"},
		{"a\t\tb", "a               b"},
		{"世\tb", "世      b"}, // a wide glyph is two columns of the stop
		{"ab\n\tc", "ab\n        c"},
		{"one\r\ntwo\r\n", "one\ntwo\n"},
		{"one\r\r\ntwo\r", "one\ntwo"},
		{"50%\r100%\r\n", "50%\r100%\n"}, // a command redrawing its line
		{"a\rb\tc", "a\rb     c"},        // ␍ is a column of the stop
		{"a\x1bb", "a\x1bb"},
	} {
		if got := ExpandTabs(tc.in); got != tc.want {
			t.Errorf("ExpandTabs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if n := testing.AllocsPerRun(100, func() { _ = ExpandTabs("no tab here") }); n != 0 {
		t.Errorf("ExpandTabs allocated %v times for a string with nothing to expand", n)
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

// benchFrame is a full frame of printable ASCII in one style: the common
// cell.
func benchFrame() *Buffer {
	b := NewBuffer(200, 50)
	line := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5)
	for y := 0; y < b.H; y++ {
		b.SetString(0, y, line, Style{})
	}
	return b
}

func BenchmarkEncodeASCIIFrame(b *testing.B) {
	buf := benchFrame()
	f := NewFlusher()
	dst := make([]byte, 0, 64<<10)
	b.ReportAllocs()
	for b.Loop() {
		f.Invalidate()
		dst = f.Encode(dst[:0], buf, TrueColor)
	}
}
