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
// before it reaches a cell; a raw TAB or LF in a cell is drawn as ␉ or ␊.
//
// The replacement is made where a cell is written (SetCell, which Set is,
// and SetString) so the buffer says what the screen shows, and again in
// the emitter for a cell assigned into Cells directly.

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

// drawableCell is c with its rune and its cluster made drawable.
func drawableCell(c Cell) Cell {
	if p, ok := controlPicture(c.Rune); ok {
		c.Rune = p
	}
	if c.Cluster != "" {
		c.Cluster = drawable(c.Cluster)
	}
	return c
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
