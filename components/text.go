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

// lines is the content as the rows it draws: each TAB expanded to its
// next stop and the CR of a CRLF dropped (render.ExpandTabs), then split on LF.
// A Text shows files and command output, which hold both, and the cell
// plane would draw them as ␉ and ␍ (render/controls.go). Measure and
// Render share it, so layout reserves the columns Render fills.
func (t *Text) lines() []string {
	return strings.Split(render.ExpandTabs(getStr(t.Content)), "\n")
}

func (t *Text) Measure(avail gooey.Size) gooey.Size {
	lines := t.lines()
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
	for i, line := range t.lines() {
		if i >= t.Bounds().H {
			break
		}
		f.Cells.SetString(t.Bounds().X, t.Bounds().Y+i, clipCols(line, t.Bounds().W), style)
	}
}

// Semantics reports the text as the Name.
func (t *Text) Semantics() gooey.Semantics {
	return gooey.Semantics{Role: gooey.RoleText, Name: getStr(t.Content)}
}
