package view

import (
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/hosts/player/internal/escape"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// page is a document's Content which, when an edit of it does not load,
// shows why under the tree that is still up. The next edit that loads has a
// tree of its own, and takes the reason away with the old one.
type page struct {
	gooey.Content
	app *gooey.App
}

func (p *page) Build() (gooey.Component, error) {
	root, err := p.Content.Build()
	// With no tree up there is nothing to show it under: Run returns it.
	if err != nil && p.app.Composer() != nil {
		p.explain(err)
	}
	return root, err
}

func (p *page) explain(err error) {
	why := "This edit does not load, so the page is as it was before it.\n" + err.Error()
	up := p.app.Composer()
	if s, ok := up.Root().(*stale); ok {
		s.reason.text.Set(why)
		return
	}
	focused := up.Focus().Focused()
	p.app.Swap(&stale{page: up.Root(), reason: reason{text: prop.NewSource(why)}})
	if focused != nil {
		p.app.Composer().Focus().SetFocus(focused)
	}
}

// stale is a page whose last edit does not load, over the reason.
type stale struct {
	gooey.Base
	page   gooey.Component
	reason reason
	rows   int // of the reason, as measured
}

func (s *stale) ChildComponents() []gooey.Component {
	return []gooey.Component{s.page, &s.reason}
}

// Measure gives the reason the rows it needs, up to a third of them all.
func (s *stale) Measure(avail gooey.Size) gooey.Size {
	most := max(1, avail.H/3)
	s.rows = min(gooey.MeasureChild(&s.reason, gooey.Size{W: avail.W, H: most}).H, avail.H)
	gooey.MeasureChild(s.page, gooey.Size{W: avail.W, H: avail.H - s.rows})
	return avail
}

func (s *stale) Arrange(b gooey.Rect) {
	s.Base.Arrange(b)
	rows := min(s.rows, b.H)
	gooey.ArrangeChild(s.page, gooey.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H - rows})
	gooey.ArrangeChild(&s.reason, gooey.Rect{X: b.X, Y: b.Y + b.H - rows, W: b.W, H: rows})
}

func (s *stale) Render(*gooey.Frame) {}

// reason is text on a ground of its own, broken where a row ends.
type reason struct {
	gooey.Base
	text *prop.Property[string]
}

var reasonStyle = render.Style{Fg: render.RGB(255, 255, 255), Bg: render.RGB(140, 20, 20)}

func (r *reason) Measure(avail gooey.Size) gooey.Size {
	return gooey.Size{W: avail.W, H: min(len(broken(r.text.Get(), avail.W)), avail.H)}
}

func (r *reason) Render(f *gooey.Frame) {
	b := r.Bounds()
	lines := broken(r.text.Get(), b.W)
	for y := range b.H {
		f.Cells.SetString(b.X, b.Y+y, strings.Repeat(" ", b.W), reasonStyle)
		if y < len(lines) {
			f.Cells.SetString(b.X, b.Y+y, lines[y], reasonStyle)
		}
	}
}

func (r *reason) Semantics() gooey.Semantics {
	return gooey.Semantics{Role: gooey.RoleText, Name: r.text.Get()}
}

// broken is text in lines of at most w columns, broken at a space where
// there is one. Its control characters are escaped: the text can be a
// document's.
func broken(text string, w int) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		row := ""
		for _, word := range strings.Fields(escape.Controls(line)) {
			switch {
			case row == "":
				row = word
			case render.StringWidth(row)+1+render.StringWidth(word) <= w:
				row += " " + word
			default:
				lines, row = append(lines, row), word
			}
			for render.StringWidth(row) > w {
				head := render.ClipCols(row, w)
				if head == "" {
					break
				}
				lines, row = append(lines, head), row[len(head):]
			}
		}
		lines = append(lines, row)
	}
	return lines
}
