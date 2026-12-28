//go:build linux

package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// startRun runs the document src through Run with link's Render set to
// override, and returns what it publishes.
func startRun(t *testing.T, src, override string) *running {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.gooey"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPTY(t)
	r := &running{trees: make(chan string, 256)}
	link := &Link{Publish: func(s string) { r.trees <- s }, Take: r.take, Render: override}
	done := make(chan error, 1)
	go func() {
		err := Run(os.DirFS(dir), "p.gooey", nil, link, gooey.WithTerminal(p.open))
		if err != nil {
			t.Errorf("Run: %v", err) // a document that does not build ends here
		}
		done <- err
	}()
	t.Cleanup(func() {
		r.send(`{"close":{}}`)
		<-done
	})
	return r
}

const twoLooks = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x" %RENDER%>
  <x:Property Name="T" Type="string"/>
  <VStack>
    <Button Content="Go"/>
    <TextBox Prompt="name " Text="{{.T}}" Width="12"/>
    <TextBox Text="{{.T}}" Width="12"/>
  </VStack>
</Gooey>`

func TestThePagesRenderIsInTheMessage(t *testing.T) {
	for _, c := range []struct{ attr, override, want string }{
		{``, "", ""},
		{`Render="cells"`, "", ""},
		{`Render="desktop"`, "", "desktop"},
		{`Render="desktop"`, markup.RenderCells, ""},
		{``, markup.RenderDesktop, "desktop"},
	} {
		t.Run(c.attr+"/"+c.override, func(t *testing.T) {
			r := startRun(t, strings.Replace(twoLooks, "%RENDER%", c.attr, 1), c.override)
			raw := r.next(t)
			m := parse(t, raw)
			if m.Render != c.want {
				t.Fatalf("render = %q, want %q", m.Render, c.want)
			}
			// A page in cells gets the message it always had.
			if c.want == "" && (strings.Contains(raw, `"render"`) || strings.Contains(raw, `"prompt"`) || strings.Contains(raw, `"covered"`)) {
				t.Errorf("a page in cells is told about the desktop's look: %s", raw)
			}
			if c.want != "" {
				var got []any
				for _, n := range all(m.Root, byRole("field")) {
					got = append(got, n.Hints["prompt"])
				}
				if len(got) != 2 || got[0] != 5.0 || got[1] != nil {
					t.Errorf("the text boxes' prompts are %v wide, want 5 and none", got)
				}
			}
		})
	}
}

// all is n and what is under it that ok accepts, in document order.
func all(n *Node, ok func(*Node) bool) []*Node {
	var got []*Node
	if ok(n) {
		got = append(got, n)
	}
	for _, c := range n.Children {
		got = append(got, all(c, ok)...)
	}
	return got
}

func covered(m Message) string {
	var got []string
	for _, n := range all(m.Root, func(n *Node) bool { return n.Covered }) {
		got = append(got, n.Role+" "+n.Label)
	}
	return strings.Join(got, ", ")
}

// An open menu lies over the buttons under it and not over the one beside
// it; closed, it covers nothing. The frame around them all is partly under
// it too.
func TestAnOpenMenuCoversWhatIsUnderIt(t *testing.T) {
	r := startRun(t, `<Gooey xmlns="wonderforge.io/gooey/2026" Render="desktop">
  <Grid Rows="1,*" Cols="60">
    <MenuBar>
      <Menu Title="_File"><MenuItem Text="_Open"/><MenuItem Text="_Close"/></Menu>
    </MenuBar>
    <VStack Grid.Row="1">
      <Button Content="under"/>
      <HStack Gap="40"><Button Content="u2"/><Button Content="beside"/></HStack>
      <Text>-</Text><Text>-</Text><Text>-</Text><Text>-</Text>
      <Button Content="below"/>
    </VStack>
  </Grid>
</Gooey>`, "")
	if got := covered(parse(t, r.next(t))); got != "" {
		t.Fatalf("with the menu closed, covered: %s", got)
	}
	r.send(`{"keys":{"gestures":["alt+f"]}}`)
	m := r.until(t, "the menu covers the buttons", func(m Message) bool { return covered(m) != "" })
	if got, want := covered(m), "button under, button u2"; got != want {
		t.Errorf("covered = %q, want %q", got, want)
	}
	r.send(`{"keys":{"gestures":["esc"]}}`)
	r.until(t, "the closed menu covers nothing", func(m Message) bool { return covered(m) == "" })
}

// Two components on the same cells of a Canvas: the later one is on top.
func TestALaterElementCoversAnEarlierOne(t *testing.T) {
	r := startRun(t, `<Gooey xmlns="wonderforge.io/gooey/2026" Render="desktop">
  <Canvas>
    <Button Canvas.Left="0" Canvas.Top="0" Content="first"/>
    <Button Canvas.Left="4" Canvas.Top="0" Content="second"/>
    <Button Canvas.Left="0" Canvas.Top="2" Content="third"/>
  </Canvas>
</Gooey>`, "")
	if got, want := covered(parse(t, r.next(t))), "button first"; got != want {
		t.Errorf("covered = %q, want %q", got, want)
	}
}

// lift is an overlay at a rank that shows its children where they say.
type lift struct {
	gooey.Base
	at   gooey.Rect
	rank int
	kids []gooey.Component
}

func (l *lift) OverlaysPage()                      {}
func (l *lift) OverlayRank() int                   { return l.rank }
func (l *lift) ChildComponents() []gooey.Component { return l.kids }
func (l *lift) Render(*gooey.Frame)                {}
func (l *lift) Measure(a gooey.Size) gooey.Size    { return a }
func (l *lift) Arrange(gooey.Rect) {
	l.Base.Arrange(l.at)
	for _, k := range l.kids {
		gooey.ArrangeChild(k, l.at)
	}
}

// What covers what is the order the Composer painted in: a higher rank is
// over a lower one declared after it, an overlay in an overlay stays in its
// place there whatever its own rank, and one in a frame on the page is
// lifted out of the frame and so covers it.
func TestCoveredFollowsThePaintOrder(t *testing.T) {
	button := func(s string) gooey.Component { return &components.Button{Content: prop.NewSource(s)} }
	page := button("page")
	gooey.LayoutOf(page).Top = 5
	frame := &components.Border{Child: &lift{at: gooey.Rect{X: 20, Y: 0, W: 8, H: 1}, kids: []gooey.Component{button("in a frame")}}}
	gooey.LayoutOf(frame).Left = 15
	c := gooey.NewComposer(&components.Canvas{Children: []gooey.Component{
		&lift{at: gooey.Rect{X: 0, Y: 0, W: 10, H: 1}, rank: 20, kids: []gooey.Component{
			button("high"),
			&lift{at: gooey.Rect{X: 0, Y: 2, W: 10, H: 1}, kids: []gooey.Component{button("nested")}},
		}},
		&lift{at: gooey.Rect{X: 0, Y: 0, W: 10, H: 3}, rank: 10, kids: []gooey.Component{button("low")}},
		page,
		frame,
	}}, 40, 10)
	t.Cleanup(c.Close)
	c.Frame()
	root := mirror(c.Root(), "r", nil, c.Focus(), map[gooey.Component]bool{})
	(&drawer{desktop: true}).covered(c, root)
	if got, want := covered(Message{Root: root}), "button low, group "; got != want {
		t.Errorf("covered = %q, want %q", got, want)
	}
}

func TestBoth(t *testing.T) {
	a := gooey.Rect{X: 0, Y: 0, W: 4, H: 2}
	for _, c := range []struct{ b, want gooey.Rect }{
		{gooey.Rect{X: 2, Y: 1, W: 9, H: 9}, gooey.Rect{X: 2, Y: 1, W: 2, H: 1}},
		{gooey.Rect{X: 4, Y: 0, W: 2, H: 2}, gooey.Rect{}},
		{gooey.Rect{X: 1, Y: 1, W: 0, H: 1}, gooey.Rect{}},
	} {
		if got := both(a, c.b); got != c.want {
			t.Errorf("both(%v, %v) = %v, want %v", a, c.b, got, c.want)
		}
	}
}
