package view

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// Screen is what the app has drawn, the part of the message the page
// shows: the cells of each row and the pictures over them. The tree beside
// it says what the parts are, for the pointer's shape and for a screen
// reader.
//
// The page draws these cells and not the tree's own idea of a page because
// a tree has no layers, no clipping and no look for a component it does not
// know: with them a document opens in the window as it does in a terminal.
type Screen struct {
	// Styles is what a Span's S counts into. Styles[0] is the default.
	Styles []Style `json:"styles"`
	// Rows has one entry per row, top to bottom, empty for a blank one.
	Rows [][]Span `json:"rows"`
	// Images are the pictures, in paint order.
	Images []Picture `json:"images,omitempty"`
}

// Span is text in one style from column X, W columns wide. A glyph the
// page's font may not hold at exactly one column (an emoji, CJK, a symbol)
// is a run of its own, so the page can place what follows it.
type Span struct {
	X int    `json:"x"`
	W int    `json:"w"`
	T string `json:"t"`
	S int    `json:"s,omitempty"`
}

// Picture is an image over the cells of a rectangle.
type Picture struct {
	Bounds Rect `json:"bounds"`
	// Src is a data: URL of a PNG.
	Src string `json:"src"`
}

// The cell the page's pictures are drawn for, in pixels: components that
// draw pixels (ColorPicker, a pixel button's chrome, a menu's icons) make
// them at this size, and the page scales them to its own cell.
const cellW, cellH = 10, 20

// The height of that cell where the page draws a desktop's controls: its
// rows are taller there (hosts/web/src/main.ts, measure).
const desktopCellH = 27

// Options make an App draw for the page: 24-bit color, and pictures kept as
// pictures (they are half blocks to a terminal that draws none).
func Options() []gooey.Option { return options("") }

// options is Options for a page drawn as render says.
func options(mode string) []gooey.Option {
	return []gooey.Option{gooey.WithCaps(capsOf(mode)), gooey.WithGraphics(plane{})}
}

// capsOf is what a page drawn as mode says can show.
func capsOf(mode string) term.Caps {
	h := cellH
	if mode == markup.RenderDesktop {
		h = desktopCellH
	}
	return term.Caps{Color: render.TrueColor, CellW: cellW, CellH: h}
}

// plane is an encoder that sends nothing: the pictures go to the page in
// the message, not to a terminal.
type plane struct{}

func (plane) Name() string { return "view" }

func (plane) Encode(*[]byte, image.Image, int, int, int, int) error { return nil }

// drawer reads screens, and keeps the pictures it encoded for the last one.
type drawer struct {
	desktop bool      // the page draws a desktop's controls (markup.RenderDesktop)
	kept    []encoded // made for desktop as it is now
	top     []int32   // desktop's scratch: the last piece on each cell
}

type encoded struct {
	p   graphics.Placement
	src string
}

// screen reads what c last drew. UI goroutine only.
func (d *drawer) screen(c *gooey.Composer) *Screen {
	s := &Screen{Styles: []Style{{}}}
	at := map[render.Style]int{{}: 0}
	style := func(st render.Style) int {
		i, ok := at[st]
		if !ok {
			i = len(s.Styles)
			at[st] = i
			s.Styles = append(s.Styles, *cssOf(st))
		}
		return i
	}
	b := c.Cells()
	for y := range b.H {
		s.Rows = append(s.Rows, rowOf(b, y, style))
	}
	var kept []encoded
	for _, p := range c.Placements() {
		if p.Img == nil || p.Cols <= 0 || p.Rows <= 0 {
			continue
		}
		e := encoded{p: p}
		for _, old := range d.kept {
			if old.p.SameImage(p) && old.p.Cols == p.Cols && old.p.Rows == p.Rows {
				e.src = old.src
				break
			}
		}
		if e.src == "" {
			e.src = pngURL(p, d.desktop)
		}
		if e.src != "" {
			kept = append(kept, e)
			s.Images = append(s.Images, Picture{Bounds: Rect{X: p.Col, Y: p.Row, W: p.Cols, H: p.Rows}, Src: e.src})
		}
	}
	d.kept = kept
	return s
}

// rowOf is row y's runs. The blanks that show nothing, at the end of a run
// or between two, are left out.
func rowOf(b *render.Buffer, y int, style func(render.Style) int) []Span {
	runs := []Span{}
	var text strings.Builder
	var cur Span
	var st render.Style
	open := false
	flush := func() {
		if !open {
			return
		}
		open = false
		cur.T = text.String()
		text.Reset()
		if !drawsBlank(st) {
			t := strings.TrimRight(cur.T, " ")
			cur.W -= len(cur.T) - len(t)
			cur.T = t
		}
		if cur.W > 0 {
			runs = append(runs, cur)
		}
	}
	for x := 0; x < b.W; x++ {
		c := b.At(x, y)
		if c.Rune == render.Continuation {
			continue // counted with the glyph before it
		}
		t := c.Text()
		if t == "" || t == "\x00" {
			t = " "
		}
		w := 1
		for x+w < b.W && b.At(x+w, y).Rune == render.Continuation {
			w++
		}
		if w > 1 || !plain(t) {
			flush()
			// A bar is one block over and over: one span, w of them.
			if n := len(runs) - 1; w == 1 && c.Rune >= 0x2580 && c.Rune < 0x25a0 && n >= 0 && runs[n].X+runs[n].W == x &&
				runs[n].S == style(c.Style) && strings.HasPrefix(runs[n].T, t) {
				runs[n].T += t
				runs[n].W++
				continue
			}
			runs = append(runs, Span{X: x, W: w, T: t, S: style(c.Style)})
			continue
		}
		if open && c.Style != st {
			flush()
		}
		if !open {
			if t == " " && !drawsBlank(c.Style) {
				continue
			}
			open, st = true, c.Style
			cur = Span{X: x, S: style(st)}
		}
		text.WriteString(t)
		cur.W++
	}
	flush()
	return runs
}

// drawsBlank reports whether a blank in style s shows.
func drawsBlank(s render.Style) bool { return s.Bg.Set || s.Reverse || s.Underline }

// plain reports whether every monospaced font draws t in one column:
// Latin text, and the lines and blocks a frame is drawn with.
func plain(t string) bool {
	r := []rune(t)
	return len(r) == 1 && (r[0] >= ' ' && r[0] < 0x7f || r[0] >= 0xa1 && r[0] < 0x250 && r[0] != 0xad ||
		r[0] >= 0x2500 && r[0] < 0x2580)
}

// pngURL is p's image as a data: URL, or "" when it cannot be encoded. It is
// no larger than twice the cells it covers. For a desktop page, which shows
// some pictures in their own shape and not in their cells', a larger one is
// made smaller in its own shape, until one side fits.
func pngURL(p graphics.Placement, desktop bool) string {
	img := p.Img
	size := img.Bounds().Size()
	if size.X <= 0 || size.Y <= 0 {
		return ""
	}
	if desktop {
		if by := max(float64(p.Cols*cellW*2)/float64(size.X), float64(p.Rows*desktopCellH*2)/float64(size.Y)); by < 1 {
			img = graphics.Scale(img, max(1, int(float64(size.X)*by+0.5)), max(1, int(float64(size.Y)*by+0.5)))
		}
	} else if w, h := p.Cols*cellW*2, p.Rows*cellH*2; size.X > w || size.Y > h {
		img = graphics.Scale(img, min(size.X, w), min(size.Y, h))
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}
