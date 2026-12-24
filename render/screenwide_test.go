package render

import (
	"strings"
	"testing"
)

func screenWith(t *testing.T, w, h int, writes ...string) *Screen {
	t.Helper()
	s := NewScreen(w, h)
	for _, b := range writes {
		if _, err := s.Write([]byte(b)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// screenRow reads through RowText, so a wide glyph is asserted as itself.
func screenRow(s *Screen, y int) string { return strings.TrimRight(RowText(s.Buf, y), " ") }

// TestAReplayedFlushGivesBackTheBuffer is what the model is for, on text that
// is not one column per rune (#737).
func TestAReplayedFlushGivesBackTheBuffer(t *testing.T) {
	b := NewBuffer(12, 4)
	b.SetString(0, 0, "世界 e\u0301x|", Style{})
	b.SetString(0, 1, "\u26a0\ufe0f ok \U0001F1EB\U0001F1F7|", Style{Bold: true})
	b.SetString(0, 2, "0123456789世", Style{})
	b.SetString(0, 3, "\U0001F468\u200D\U0001F469\u200D\U0001F467 fam", Style{})
	var sb strings.Builder
	if err := Flush(&sb, b, TrueColor); err != nil {
		t.Fatal(err)
	}
	// One rune per write, and then one byte: a pty cuts a stream anywhere.
	s := screenWith(t, 12, 4, strings.Split(sb.String(), "")...)
	bytewise := NewScreen(12, 4)
	for i := range sb.Len() {
		if _, err := bytewise.Write([]byte{sb.String()[i]}); err != nil {
			t.Fatal(err)
		}
	}
	for y := range b.H {
		for x := range b.W {
			if got, want := s.Buf.At(x, y), b.At(x, y); got != want {
				t.Errorf("cell (%d,%d) is %+v, want %+v", x, y, got, want)
			}
			if got, want := bytewise.Buf.At(x, y), b.At(x, y); got != want {
				t.Errorf("byte by byte, cell (%d,%d) is %+v, want %+v", x, y, got, want)
			}
		}
	}
}

func TestTheCursorMovesByColumns(t *testing.T) {
	for _, tc := range []struct {
		name, write string
		x, y        int
		rows        []string
	}{
		{"a wide glyph", "世", 2, 0, []string{"世"}},
		{"a combining mark", "e\u0301", 1, 0, []string{"e\u0301"}},
		{"a selector that widens", "\u26a0\ufe0f", 2, 0, []string{"\u26a0\ufe0f"}},
		{"a selector with no room to widen", "abc\u26a0\ufe0f", 3, 0, []string{"abc\u26a0", ""}},
		{"a wide glyph in the last two columns", "ab世", 3, 0, []string{"ab世"}},
		{"and the next rune wraps", "ab世c", 1, 1, []string{"ab世", "c"}},
		{"a wide glyph with one column left", "abc世", 2, 1, []string{"abc", "世"}},
		{"the same without autowrap", "\x1b[?7labc世", 3, 0, []string{"abc", ""}},
		{"a mark after a full row", "abcd\u0301e", 1, 1, []string{"abcd\u0301", "e"}},
		{"a mark after a cursor move", "ab\x1b[1;1H\u0301", 0, 0, []string{"ab"}},
		{"a mark on an empty screen", "\u0301a", 1, 0, []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := screenWith(t, 4, 2, tc.write)
			if x, y := s.Cursor(); x != tc.x || y != tc.y {
				t.Errorf("the cursor is at (%d,%d), want (%d,%d)", x, y, tc.x, tc.y)
			}
			for y, want := range tc.rows {
				if got := screenRow(s, y); got != want {
					t.Errorf("row %d is %q, want %q", y, got, want)
				}
			}
		})
	}
}

func TestAResizeEndsTheCluster(t *testing.T) {
	s := screenWith(t, 10, 2, "abc")
	s.Resize(10, 2)
	if _, err := s.Write([]byte("\u0301x")); err != nil {
		t.Fatal(err)
	}
	if got := screenRow(s, 0); got != "x" {
		t.Errorf("the row is %q, want %q: the mark joined a glyph that is gone", got, "x")
	}
}

// TestAnEditThatCutsAWideGlyphBlanksIt: a half that stays is a column that the
// flusher skips, or a glyph that moves the rest of the row.
func TestAnEditThatCutsAWideGlyphBlanksIt(t *testing.T) {
	for _, tc := range []struct{ name, edit, want string }{
		{"insert in the glyph", "\x1b[1;2H\x1b[@", "   bcd"},
		{"insert pushes it over the edge", "\x1b[1;1H\x1b[2Pbcd世\x1b[1;1H\x1b[2@", "  bcd"},
		{"delete its second half", "\x1b[1;2H\x1b[P", " bcd"},
		{"erase its second half", "\x1b[1;2H\x1b[X", "  bcd"},
		{"erase the screen from its second half", "\x1b[1;2H\x1b[J", ""},
		{"erase the screen up to its first half", "\x1b[1;1H\x1b[1J", "  bcd"},
		{"erase the line up to its first half", "\x1b[1;1H\x1b[1K", "  bcd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := screenWith(t, 6, 1, "世bcd", tc.edit)
			if got := screenRow(s, 0); got != tc.want {
				t.Errorf("the row is %q, want %q", got, tc.want)
			}
			if n := StringWidth(RowText(s.Buf, 0)); n != 6 {
				t.Errorf("the row is %d columns wide, want 6: half a glyph is left", n)
			}
		})
	}
}
