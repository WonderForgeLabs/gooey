//go:build linux

package view

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/render"
)

// lines is the text of m's rows, as the page places it.
func lines(m Message) []string {
	out := make([]string, len(m.Screen.Rows))
	for y, runs := range m.Screen.Rows {
		var b strings.Builder
		x := 0
		for _, r := range runs {
			b.WriteString(strings.Repeat(" ", r.X-x))
			b.WriteString(r.T)
			x = r.X + r.W
		}
		out[y] = b.String()
	}
	return out
}

func shows(text string) func(Message) bool {
	return func(m Message) bool { return strings.Contains(strings.Join(lines(m), "\n"), text) }
}

// styleAt is the style of the cell at x, y.
func styleAt(m Message, x, y int) Style {
	for _, r := range m.Screen.Rows[y] {
		if x >= r.X && x < r.X+r.W {
			return m.Screen.Styles[r.S]
		}
	}
	return Style{}
}

func write(t *testing.T, name, doc string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const head = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Who" Type="string" Default="ab"/>
`

// Every cell of the App's buffer is in the message at its place, in its
// style, wide glyphs, blocks and overlapping layers included.
func TestTheScreenIsTheAppsCells(t *testing.T) {
	dir := write(t, "layers.gooey", head+`
  <Gooey.Resources>
    <Style Key="under" Fg="#ffaa3c" Bg="#12121e"/>
    <Style Key="glass" Fg="#ffffff" Bg="#80ff0000" Bold="true"/>
    <Style Key="back" Fg="#00ff00" Reverse="true"/>
  </Gooey.Resources>
  <VStack>
    <Text>é 世界 ✓ 👩‍🚀 x</Text>
    <Text Style="back">▁▂▃██▌▌ │─┼</Text>
    <Canvas Width="40" Height="4">
      <Text Canvas.Left="0" Canvas.Top="0" Style="under">underneath, still here</Text>
      <Text Canvas.Left="6" Canvas.Top="0" Style="glass">OVER</Text>
    </Canvas>
    <TextBox Text="{{.Who}}"/>
  </VStack>
</Gooey>`)
	r := start(t, dir, "layers.gooey")
	m := parse(t, r.next(t))
	bridge := control.NewBridge(r.app.Post, 0)
	if err := bridge.Do(func() error {
		b := r.app.Composer().Cells()
		if len(m.Screen.Rows) != b.H {
			t.Fatalf("%d rows, want %d", len(m.Screen.Rows), b.H)
		}
		for y := range b.H {
			at := map[int]rune{}
			for _, s := range m.Screen.Rows[y] {
				if s.W == len([]rune(s.T)) {
					for i, c := range []rune(s.T) {
						at[s.X+i] = c
					}
					continue
				}
				if got := b.At(s.X, y).Text(); got != s.T {
					t.Errorf("wide glyph at %d,%d is %q, want %q", s.X, y, s.T, got)
				}
				for i := range s.W {
					at[s.X+i] = -1
				}
			}
			for x := range b.W {
				c := b.At(x, y)
				got, ok := at[x]
				blank := c.Text() == " " || c.Text() == ""
				if !ok && !blank || ok && got >= 0 && string(got) != c.Text() {
					t.Errorf("cell %d,%d is %q, want %q", x, y, string(got), c.Text())
				}
				if want := *cssOf(c.Style); (!blank || drawsBlank(c.Style)) && styleAt(m, x, y) != want {
					t.Errorf("cell %d,%d has style %+v, want %+v", x, y, styleAt(m, x, y), want)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := lines(m)[2]; got != "undernOVER, still here" {
		t.Errorf("the layers read %q", got)
	}
	// #80ff0000 over #12121e: 255*128/255 + 18*127/255, and so on.
	if got := styleAt(m, 7, 2).Bg; got != "#89090f" {
		t.Errorf("the layer's ground is %s, want the red laid over #12121e", got)
	}
}

func TestATranslucentStyleIsCSSWithAlpha(t *testing.T) {
	if got := hexOf(render.ARGB(0x80, 1, 2, 3)); got != "#01020380" {
		t.Errorf("got %s", got)
	}
	if got := hexOf(render.RGB(1, 2, 3)); got != "#010203" {
		t.Errorf("got %s", got)
	}
}

// A menu is no element of the tree. It opens on the screen under the mouse.
func TestAMenuOpensOnTheScreen(t *testing.T) {
	dir := write(t, "menu.gooey", head+`
  <VStack>
    <MenuBar>
      <Menu Title="File">
        <MenuItem Text="Open a page" Command="{{.Go}}"/>
      </Menu>
    </MenuBar>
    <Text>below</Text>
  </VStack>
</Gooey>`)
	r := startWith(t, dir, "menu.gooey", map[string]any{"Go": gooey.NewCommand(func() {})})
	m := r.until(t, "the bar shows", shows("File"))
	if shows("Open a page")(m) {
		t.Fatal("the menu is open before a click")
	}
	r.send(`{"mouse":{"kind":"press","x":2,"y":0,"button":"left"}}`, `{"mouse":{"kind":"release","x":2,"y":0,"button":"left"}}`)
	r.until(t, "the menu is open", shows("Open a page"))
}

// The picture crosses as a picture, where the document has it.
func TestAPictureIsInTheMessage(t *testing.T) {
	dir := write(t, "pic.gooey", head+`
  <VStack><Text>a</Text><Image Src="dot.png" Cols="6" Rows="3" HAlign="Start"/></VStack>
</Gooey>`)
	img := image.NewRGBA(image.Rect(0, 0, 900, 9))
	for x := range 900 {
		for y := range 9 {
			img.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	f, err := os.Create(filepath.Join(dir, "dot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	r := start(t, dir, "pic.gooey")
	m := r.until(t, "a picture shows", func(m Message) bool { return len(m.Screen.Images) == 1 })
	p := m.Screen.Images[0]
	if p.Bounds != (Rect{X: 0, Y: 1, W: 6, H: 3}) || !strings.HasPrefix(p.Src, "data:image/png;base64,iVBOR") {
		t.Errorf("picture %+v %.40s", p.Bounds, p.Src)
	}
	if shows("▀")(m) || shows("█")(m) {
		t.Error("the picture is drawn as blocks too")
	}
}

// A page in cells gets its pictures no larger than twice their cells, each
// side for itself, as it did before there was a desktop look; a desktop
// page gets them in their own shape.
func TestThePictureIsNoLargerThanItNeedsToBe(t *testing.T) {
	for _, c := range []struct {
		w, h, cellsW, cellsH, deskW, deskH int
	}{
		{900, 9, 120, 9, 900, 9},
		{400, 600, 120, 120, 120, 180},
		{50, 40, 50, 40, 50, 40},
	} {
		p := graphics.Placement{Img: image.NewRGBA(image.Rect(0, 0, c.w, c.h)), Cols: 6, Rows: 3}
		for _, look := range []struct {
			desktop bool
			w, h    int
		}{{false, c.cellsW, c.cellsH}, {true, c.deskW, c.deskH}} {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(pngURL(p, look.desktop), "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got.Width != look.w || got.Height != look.h {
				t.Errorf("%dx%d, desktop %v: sent %dx%d, want %dx%d", c.w, c.h, look.desktop, got.Width, got.Height, look.w, look.h)
			}
		}
	}
}

// ctrl+c ends the App as it does in a terminal, unless something in the
// App takes it: a text box with a selection copies.
func TestCtrlCQuitsWhenNothingTakesIt(t *testing.T) {
	r := start(t, write(t, "box.gooey", head+`<TextBox Text="{{.Who}}"/></Gooey>`), "box.gooey")
	r.next(t)
	r.send(`{"keys":{"gestures":["home","shift+end"]}}`)
	r.until(t, "the text is selected", func(m Message) bool {
		n := find(m.Root, byRole("field"))
		return n != nil && n.Selection != nil
	})
	r.send(`{"keys":{"gestures":["ctrl+c"]}}`)
	select {
	case <-r.app.Done():
		t.Fatal("ctrl+c with a selection ended the app")
	case <-time.After(300 * time.Millisecond):
	}
	// The page says a ctrl+letter's shift. To the App it is ctrl+c, but it is
	// not the quit key.
	r.send(`{"keys":{"gestures":["end"]}}`, `{"keys":{"gestures":["ctrl+shift+c"]}}`)
	select {
	case <-r.app.Done():
		t.Fatal("ctrl+shift+c ended the app")
	case <-time.After(300 * time.Millisecond):
	}
	r.send(`{"keys":{"gestures":["ctrl+c"]}}`)
	select {
	case <-r.app.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("ctrl+c did not end the app")
	}
}

func TestAResizeResizesTheApp(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	r.next(t)
	r.send(`{"resize":{"cols":0,"rows":9}}`, `{"resize":{"cols":64,"rows":20}}`)
	m := r.until(t, "the app is 64 by 20", func(m Message) bool { return m.Cols == 64 && len(m.Screen.Rows) == 20 })
	// hello.gooey's root has a margin of one column at each side.
	if m.Rows != 20 || m.Root.Bounds.W != 62 {
		t.Errorf("rows %d, root %+v", m.Rows, m.Root.Bounds)
	}
}
