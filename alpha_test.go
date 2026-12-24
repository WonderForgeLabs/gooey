package gooey_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// A white glyph under half-transparent red: the glyph shows through the
// blank cells of the red, and the red over it is one tint, not two, after
// it repaints alone.
func TestATranslucentTextTintsWhatIsUnderIt(t *testing.T) {
	under := &components.Text{Content: prop.NewSource("abc"), Style: prop.NewSource(render.Style{Fg: render.RGB(255, 255, 255), Bg: render.RGB(0, 0, 100)})}
	top := prop.NewSource("X")
	glass := &components.Text{Content: top, Style: prop.NewSource(render.Style{Fg: render.RGB(0, 255, 0), Bg: render.ARGB(128, 255, 0, 0)})}
	c := gooey.NewComposer(&components.Canvas{Children: []gooey.Component{under, glass}}, 5, 1)
	c.Frame()
	want := render.RGB(128, 0, 50)
	check := func(when, text string) {
		t.Helper()
		got := ""
		for x := range 3 {
			got += c.Cells().At(x, 0).Text()
		}
		if got != text {
			t.Errorf("%s: the row reads %q, want %q", when, got, text)
		}
		if bg := c.Cells().At(0, 0).Style.Bg; bg != want {
			t.Errorf("%s: background %v, want %v", when, bg, want)
		}
		if bg := c.Cells().At(2, 0).Style.Bg; bg != render.RGB(0, 0, 100) {
			t.Errorf("%s: a cell the glass does not cover has background %v", when, bg)
		}
	}
	check("first frame", "Xbc")
	top.Set("Y")
	c.Frame()
	check("the glass repainted alone", "Ybc")
	if _, n := c.Frame(); n != 0 {
		t.Errorf("an idle frame painted %d components", n)
	}
	under.Content.Set("de")
	c.Frame()
	if got := c.Cells().At(1, 0).Text(); got != "e" {
		t.Errorf("after the text beneath changed, column 1 is %q, want e", got)
	}
}

// Glass with a background over text: the text shows, tinted.
func TestATranslucentPanelIsGlass(t *testing.T) {
	under := &components.Text{Content: prop.NewSource("hello world"), Style: prop.NewSource(render.Style{Fg: render.RGB(200, 200, 200)})}
	label := prop.NewSource("ok")
	panel := &components.Border{Child: &components.Text{Content: label}, Background: prop.NewSource(render.ARGB(51, 0, 0, 255))}
	gooey.L(under, gooey.Layout{Top: 1})
	gooey.L(panel, gooey.Layout{Width: 9, Height: 3})
	c := gooey.NewComposer(&components.Canvas{Children: []gooey.Component{under, panel}}, 12, 3)
	c.Frame()
	for range 2 {
		cell := c.Cells().At(4, 1)
		if cell.Text() != "o" || cell.Style.Fg != render.RGB(160, 160, 211) || cell.Style.Bg != render.RGB(0, 0, 51) {
			t.Errorf("under the glass: %q %+v", cell.Text(), cell.Style)
		}
		label.Set("OK")
		c.Frame()
	}
}

// A tab that was selected drew its header reversed. The header it draws
// next names no background, and does not go on its own old bar.
func TestAHeaderLosesItsBarWhenTheSelectionMoves(t *testing.T) {
	sel := prop.NewSource(0)
	tabs := &components.Tabs{Selected: sel, Style: prop.NewSource(render.Style{Fg: render.RGB(255, 170, 60)}),
		Items: []components.TabItem{{Header: prop.NewSource("one"), Content: &components.Text{Content: prop.NewSource("1")}}, {Header: prop.NewSource("two"), Content: &components.Text{Content: prop.NewSource("2")}}}}
	c := gooey.NewComposer(&components.VStack{Children: []gooey.Component{tabs}}, 20, 3)
	c.Frame()
	if !c.Cells().At(1, 0).Style.Reverse {
		t.Fatalf("the selected header is %+v, want it reversed", c.Cells().At(1, 0).Style)
	}
	sel.Set(1)
	c.Frame()
	if st := c.Cells().At(1, 0).Style; st.Reverse || st.Bg.Set {
		t.Errorf("the header that was selected is %+v, want no background", st)
	}
}

// The oracle for every repaint order: after any change, a composition that
// repainted only what changed shows the same cells as one composed new. No
// wide glyphs: one that a neighbour half covers is blanked by whichever of
// the two paints last (Buffer.healSeam).
func TestTranslucentRepaintsMatchAFreshComposition(t *testing.T) {
	colors := []render.Color{{}, render.RGB(20, 30, 40), render.ARGB(128, 255, 0, 0), render.ARGB(60, 0, 255, 0), render.ARGB(0, 9, 9, 9)}
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 7))
		style := func() render.Style {
			return render.Style{Fg: colors[r.IntN(len(colors))], Bg: colors[r.IntN(len(colors))]}
		}
		var texts []*components.Text
		var borders []*components.Border
		text := func(i int) *components.Text {
			x := &components.Text{Content: prop.NewSource(fmt.Sprintf("t%d a xyz", i)), Style: prop.NewSource(style())}
			texts = append(texts, x)
			return x
		}
		canvas := &components.Canvas{Background: prop.NewSource(colors[r.IntN(len(colors))])}
		place := func(w gooey.Component, width, height int) {
			gooey.L(w, gooey.Layout{Left: r.IntN(12), Top: r.IntN(5), Width: width, Height: height})
			canvas.Children = append(canvas.Children, w)
		}
		sel, tabStyle := prop.NewSource(0), prop.NewSource(style())
		for i := range 6 {
			if i == 3 { // between what is under it and what is over it
				place(&components.Tabs{Selected: sel, Style: tabStyle, Items: []components.TabItem{
					{Header: prop.NewSource("p"), Content: text(20)}, {Header: prop.NewSource("q"), Content: text(21)}}}, 10, 3)
			}
			if i%2 == 0 {
				place(text(i), 0, 0)
				continue
			}
			b := &components.Border{Child: &components.VStack{Children: []gooey.Component{text(i), text(i + 10)}},
				Style: prop.NewSource(style()), Background: prop.NewSource(colors[r.IntN(len(colors))])}
			borders = append(borders, b)
			place(b, 14, 4)
		}
		inc := gooey.NewComposer(canvas, 24, 8)
		inc.Frame()
		for step := range 12 {
			what := ""
			switch r.IntN(8) {
			case 0:
				x := texts[r.IntN(len(texts))]
				x.Content.Set(fmt.Sprintf("s%d bc", r.IntN(1000)))
				what = "content"
			case 1:
				texts[r.IntN(len(texts))].Style.Set(style())
				what = "text style"
			case 2:
				borders[r.IntN(len(borders))].Background.Set(colors[r.IntN(len(colors))])
				what = "border background"
			case 3:
				canvas.Background.Set(colors[r.IntN(len(colors))])
				what = "canvas background"
			case 4:
				l := gooey.LayoutOf(canvas.Children[r.IntN(len(canvas.Children))])
				l.Left, l.Top = r.IntN(12), r.IntN(5)
				what = "move"
			case 5:
				l := gooey.LayoutOf(canvas.Children[r.IntN(len(canvas.Children))])
				l.Visibility = []gooey.Visibility{gooey.Visible, gooey.Collapsed}[r.IntN(2)]
				what = "visibility"
			case 6:
				sel.Set(1 - sel.Get())
				what = "tab"
			case 7:
				tabStyle.Set(style())
				what = "tab style"
			}
			inc.Frame()
			fresh := gooey.NewComposer(canvas, 24, 8)
			fresh.Frame()
			for y := range 8 {
				for x := range 24 {
					got, want := inc.Cells().At(x, y), fresh.Cells().At(x, y)
					if got != want {
						t.Fatalf("seed %d step %d (%s): cell %d,%d is %q %+v, a fresh composition has %q %+v", seed, step, what, x, y, got.Text(), got.Style, want.Text(), want.Style)
					}
				}
			}
		}
	}
}
