package components

import (
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// Text paints a string, one buffer row per line, clipped to its
// arranged bounds. Content and Style are property handles, so a Text
// bound to a computed repaints exactly when that computed changes.
type Text struct {
	gooey.Base
	Content *prop.Property[string]
	Style   *prop.Property[render.Style]
}

func (t *Text) Measure(avail gooey.Size) gooey.Size {
	lines := textLines(getStr(t.Content))
	w := 0
	for _, l := range lines {
		// DISPLAY COLUMNS, not runes. A rune count under-reports any line
		// holding a CJK character or emoji, so layout allocated too few
		// columns and the Text overran its neighbour — with no error,
		// because the cells it wrote were exactly the ones it meant to
		// write (#358).
		if n := render.StringWidth(l); n > w {
			w = n
		}
	}
	return gooey.Size{W: min(w, avail.W), H: min(len(lines), avail.H)}
}

func (t *Text) Render(f *gooey.Frame) {
	style := getSty(t.Style)
	for i, line := range textLines(getStr(t.Content)) {
		if i >= t.Bounds().H {
			break
		}
		f.Cells.SetString(t.Bounds().X, t.Bounds().Y+i, clipCols(line, t.Bounds().W), style)
	}
}

// textLines is s as the rows a terminal would show: a CRLF or a lone
// carriage return ends a line as a newline does, a tab reaches the next
// eighth column, and any other control character is dropped. Files from a
// Windows editor and answers from the web hold all three.
func textLines(s string) []string {
	control := func(r rune) bool { return r < 0x20 && r != '\n' || r >= 0x7f && r < 0xa0 }
	if strings.IndexFunc(s, control) < 0 {
		return strings.Split(s, "\n")
	}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	for i, l := range lines {
		if strings.IndexFunc(l, control) < 0 {
			continue
		}
		var b strings.Builder
		for j, part := range strings.Split(l, "\t") {
			if j > 0 {
				b.WriteString(strings.Repeat(" ", 8-render.StringWidth(b.String())%8))
			}
			b.WriteString(strings.Map(func(r rune) rune {
				if control(r) {
					return -1
				}
				return r
			}, part))
		}
		lines[i] = b.String()
	}
	return lines
}

// Semantics reports the text as the Name.
func (t *Text) Semantics() gooey.Semantics {
	return gooey.Semantics{Role: gooey.RoleText, Name: getStr(t.Content)}
}
