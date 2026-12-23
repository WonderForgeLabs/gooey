package render

import (
	"strings"
	"unicode/utf8"
)

// Control characters never reach the terminal as themselves (#672).
//
// A cell's text goes down the wire byte for byte, between the escapes the
// flusher writes itself. So any text a document shows — a bound value, a
// file read through fs:Read, an environment value, a pack's result — could
// carry ESC, a C1 CSI or a BEL and drive the user's terminal: write its
// clipboard (OSC 52), erase the screen, move the cursor. Every writer into
// a cell therefore replaces them with a visible placeholder:
//
//   - a C0 control (U+0000–U+001F, TAB, LF and CR included) with its
//     control picture, U+2400–U+241F (ESC is ␛);
//   - DEL (U+007F) with ␡, U+2421;
//   - a C1 control (U+0080–U+009F) with U+FFFD, which is also what a byte
//     that is not UTF-8 becomes, because a lone 0x9B byte is the 8-bit CSI
//     to a terminal that is not decoding UTF-8.
//
// Each placeholder is one column, and the measures in width.go count a
// control as one column so that layout reserves the cell it draws in.
// Text that wants a tab stop or a line break has to expand or split it
// before it reaches a cell (ExpandTabs, then a split on LF); a raw TAB or
// LF in a cell is drawn as ␉ or ␊.
//
// The replacement is made where a cell is written (SetCell, which Set is,
// and SetString) so the buffer says what the screen shows, and again in
// the emitter for a cell assigned into Cells directly. A cell's text is
// one cluster, but a cluster that holds controls grows a column per
// control once they are placeholders, so neither place lets it draw
// wider than its cell: SetCell keeps at most the first two columns, and
// the emitter draws a cell assigned directly in the columns the buffer
// gives it (one, or two when a Continuation follows), keeping what fits
// and drawing U+FFFD when nothing does (fitCols).

// IsControl reports whether r is a control character: C0, DEL or C1. A
// cell never shows one as itself, so a glyph an author names must not be
// one.
func IsControl(r rune) bool {
	_, ok := controlPicture(r)
	return ok
}

// controlPicture is the placeholder for r, and whether r is a control.
func controlPicture(r rune) (rune, bool) {
	switch {
	case r >= 0 && r < 0x20:
		return 0x2400 + r, true
	case r == 0x7f:
		return 0x2421, true
	case r >= 0x80 && r < 0xa0:
		return utf8.RuneError, true
	}
	return r, false
}

// hasControl reports whether s holds a control character or a byte that
// is not UTF-8. It allocates nothing, so the paint path pays one scan.
func hasControl(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c < 0x20 || c == 0x7f {
				return true
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if n == 1 || (r >= 0x80 && r < 0xa0) {
			return true
		}
		i += n
	}
	return false
}

// drawable is s with every control character replaced by its placeholder
// and every byte that is not UTF-8 by U+FFFD. It returns s itself when
// there is nothing to replace.
func drawable(s string) string {
	if !hasControl(s) {
		return s
	}
	// strings.Map writes U+FFFD for each byte that is not UTF-8.
	return strings.Map(func(r rune) rune {
		p, _ := controlPicture(r)
		return p
	}, s)
}

// drawableCell is c with its rune and its cluster made drawable. A
// cluster that the placeholders make wider than two columns keeps its
// first two, because SetCell places a cell of one or two columns.
func drawableCell(c Cell) Cell {
	if p, ok := controlPicture(c.Rune); ok {
		c.Rune = p
	}
	if c.Cluster != "" && hasControl(c.Cluster) {
		c.Cluster = drawable(c.Cluster)
		if StringWidth(c.Cluster) > 2 {
			c.Cluster = fitCols(c.Cluster, 2)
		}
	}
	return c
}

// fitCols is s drawn in exactly w columns: s itself when it is w wide,
// else the clusters of s that fit, padded with spaces. When not even its
// first cluster fits, U+FFFD (one column) stands in for it.
func fitCols(s string, w int) string {
	if StringWidth(s) == w {
		return s
	}
	s = ClipCols(s, w)
	if s == "" {
		s = string(utf8.RuneError)
	}
	if n := w - StringWidth(s); n > 0 {
		s += strings.Repeat(" ", n)
	}
	return s
}

// cellCols is the number of columns the buffer gives the cell at (x, y):
// two when a Continuation follows it, else one.
func cellCols(b *Buffer, x, y int) int {
	if x+1 < b.W && b.Cells[y*b.W+x+1].Rune == Continuation {
		return 2
	}
	return 1
}

// controlWidth is the width of a grapheme cluster that uniseg measured
// as w: a cluster of control characters is one column per placeholder.
// Under UAX #29 a control is a cluster of its own, except CR LF, which is
// one cluster and two placeholders.
func controlWidth(cluster string, w int) int {
	if w != 0 || !hasControl(cluster) {
		return w
	}
	return utf8.RuneCountInString(cluster)
}

// TabWidth is the distance between the tab stops ExpandTabs expands to,
// in columns: a terminal's own default.
const TabWidth = 8

// ExpandTabs is s with each TAB expanded to spaces up to the next tab
// stop and the CR of each line end dropped: text that is drawn as lines
// split on LF, such as a file or a command's output.
//
// The stops are every TabWidth COLUMNS from the start of each line,
// counted as StringWidth counts them, so a wide glyph moves the stop the
// way it moves a terminal's cursor. A CR is dropped only where it ends a
// line, before an LF or at the end of s, so that a CRLF line does not end
// in ␍. A CR inside a line is a command redrawing it ("50%\r100%"):
// dropping that one would run the two texts together, so it is left in
// place, like every other control, for the cell plane to draw as its
// placeholder. It returns s itself, with no copy, when s holds no TAB and
// no CR.
func ExpandTabs(s string) string {
	if !strings.ContainsAny(s, "\t\r") {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	col := 0
	for {
		i := strings.IndexAny(s, "\t\r\n")
		if i < 0 {
			sb.WriteString(s)
			return sb.String()
		}
		sb.WriteString(s[:i])
		col += StringWidth(s[:i])
		switch s[i] {
		case '\t':
			// To the NEXT stop. A fixed run of spaces would move every
			// stop after the first.
			n := TabWidth - col%TabWidth
			sb.WriteString(strings.Repeat(" ", n))
			col += n
		case '\r':
			if rest := strings.TrimLeft(s[i:], "\r"); rest != "" && rest[0] != '\n' {
				sb.WriteByte('\r')
				col++ // its placeholder's column
			}
		case '\n':
			sb.WriteByte('\n')
			col = 0
		}
		s = s[i+1:]
	}
}
