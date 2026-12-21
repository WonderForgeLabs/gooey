// mirrorconsole: a console client of a running Gooey app, built as a
// WebAssembly component and run by a Rust host (hosts/rust/gooey-mirror).
//
// It holds no state of the app's. From the host it gets only the app's
// semantic tree (JSON: roles, values, states, focus, caret), and it lays
// that out and draws it itself, with Gooey's own markup and cell renderer,
// at this terminal's size. Every key and click it takes goes back through
// the host, which sends it into the app's one input stream; the next tree
// shows what the app did. Ctrl+C quits this client only.
//
// THROWAWAY demo (owner, 2026-12-21: "a 3rd console rust host client";
// "prove it's not the server and works all over and is real").
package export_wasi_cli_run

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"

	witTypes "go.bytecodealliance.org/pkg/wit/types"

	"wit_component/gooey_mirror_remote"
)

type rect struct{ X, Y, W, H int }

type node struct {
	Name      string         `json:"name"`
	Role      string         `json:"role"`
	Label     string         `json:"label"`
	Value     any            `json:"value"`
	States    map[string]any `json:"states"`
	Hints     map[string]any `json:"hints"`
	Focused   bool           `json:"focused"`
	Bounds    *rect          `json:"bounds"`
	Caret     *int           `json:"caret"`
	Style     *nodeStyle     `json:"style"`
	Selection *[2]int        `json:"selection"`
	Children  []*node        `json:"children"`
}

// nodeStyle is the app's resolved style for an element.
type nodeStyle struct {
	Fg, Bg                        string
	Bold, Dim, Underline, Reverse bool
}

func parseHex(h string) render.Color {
	var r, g, b uint8
	if _, err := fmt.Sscanf(h, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return render.Color{}
	}
	return render.RGB(r, g, b)
}

// view is one built screen: the markup, its values, and the app node each
// named element stands for.
type view struct {
	src    strings.Builder
	values map[string]any
	nodes  map[string]*node
	n      int
}

func (v *view) text(s string) string {
	v.n++
	k := fmt.Sprintf("t%d", v.n)
	v.values[k] = s
	return "{{." + k + "}}"
}

func (v *view) name(n *node) string {
	v.n++
	k := fmt.Sprintf("n%d", v.n)
	v.nodes[k] = n
	return k
}

// draw writes the markup for n with the SAME Gooey components the app
// uses, so every default look matches; the app's resolved style is bound
// where it sends one. Every element gets a Name, so after the build the
// app's focus, caret and picker channel can be set on the component, and
// a click can be mapped back to the element's place in the app's layout.
func (v *view) draw(n *node) {
	w := &v.src
	nm := func() string { return v.name(n) }
	st := func() string {
		if n.Style == nil {
			return ""
		}
		v.n++
		k := fmt.Sprintf("st%d", v.n)
		s := n.Style
		v.values[k] = prop.NewSource(render.Style{Fg: parseHex(s.Fg), Bg: parseHex(s.Bg), Bold: s.Bold, Dim: s.Dim, Underline: s.Underline, Reverse: s.Reverse})
		return fmt.Sprintf(` Style="{{.%s}}"`, k)
	}
	bind := func(val any) string {
		v.n++
		k := fmt.Sprintf("b%d", v.n)
		v.values[k] = val
		return "{{." + k + "}}"
	}
	num := func(x any) int {
		f, _ := x.(float64)
		return int(f)
	}
	switch n.Role {
	case "stack":
		tag := "VStack"
		if n.Hints["axis"] == "horizontal" {
			tag = "HStack"
		}
		fmt.Fprintf(w, `<%s Gap="%d">`, tag, num(n.Hints["gap"]))
		for _, c := range n.Children {
			v.draw(c)
		}
		fmt.Fprintf(w, "</%s>", tag)
	case "group":
		fmt.Fprintf(w, `<Border Name="%s" Title="%s"%s><VStack Gap="0">`, nm(), v.text(n.Label), st())
		for _, c := range n.Children {
			v.draw(c)
		}
		w.WriteString("</VStack></Border>")
	case "text":
		s := n.Label
		if str, ok := n.Value.(string); ok && str != "" {
			s = str
		}
		fmt.Fprintf(w, `<Text Name="%s"%s>%s</Text>`, nm(), st(), v.text(s))
	case "check":
		fmt.Fprintf(w, `<Checkbox Name="%s" Label="%s" Checked="%s"%s/>`, nm(), v.text(n.Label), bind(prop.NewSource(n.States["Checked"] == true)), st())
	case "choice":
		var opts []string
		if os, ok := n.Hints["options"].([]any); ok {
			for _, o := range os {
				opts = append(opts, fmt.Sprint(o))
			}
		}
		fmt.Fprintf(w, `<Segmented Name="%s" Options="%s" Selected="%s"/>`, nm(), strings.Join(opts, "|"), bind(prop.NewSource(num(n.Value))))
	case "field":
		s, _ := n.Value.(string)
		fmt.Fprintf(w, `<TextBox Name="%s" Text="%s"/>`, nm(), bind(prop.NewSource(s)))
	case "progress":
		fmt.Fprintf(w, `<ProgressBar Name="%s" Value="%s"/>`, nm(), bind(prop.NewSource(num(n.Value))))
	case "button":
		fmt.Fprintf(w, `<Button Name="%s" Content="%s"%s/>`, nm(), v.text(n.Label), st())
	case "color":
		hex, _ := n.Value.(string)
		fmt.Fprintf(w, `<ColorPicker Name="%s" Value="%s"/>`, nm(), bind(prop.NewSource(parseHex(hex))))
	default:
		if len(n.Children) == 0 {
			return
		}
		w.WriteString(`<VStack Gap="0">`)
		for _, c := range n.Children {
			v.draw(c)
		}
		w.WriteString(`</VStack>`)
	}
}

// root holds the drawn screen. It previews every key and click before the
// components below see one and sends it to the app, so those components
// only ever draw.
type root struct {
	gooey.Base
	inner gooey.Component
	named map[string]gooey.Component
	nodes map[string]*node
	poke  chan struct{}
}

func (r *root) Measure(avail gooey.Size) gooey.Size { return r.inner.Measure(avail) }
func (r *root) Arrange(b gooey.Rect) {
	r.Base.Arrange(b)
	r.inner.Arrange(b)
}
func (r *root) Render(*gooey.Frame)                {}
func (r *root) ChildComponents() []gooey.Component { return []gooey.Component{r.inner} }
func (r *root) AcceptsFocus() bool                 { return true }

func (r *root) PreviewKey(ev input.KeyEvent) bool { return r.HandleKey(ev) }

func (r *root) HandleKey(ev input.KeyEvent) bool {
	if ev.Key == input.KeyRune && ev.Rune == 'c' && ev.Mods == input.ModCtrl {
		return false // ctrl+c quits this client, it is not sent
	}
	if res := gooey_mirror_remote.Keys([]string{ev.String()}); res.IsErr() {
		status = res.Err()
	}
	nudge(r.poke)
	return true
}

// Picker geometry, as components/colorpicker.go lays it out.
const pickerLabelW, pickerReadoutW = 2, 4

func (g *root) PreviewMouse(ev input.MouseEvent) bool {
	if ev.Kind != input.MousePress || ev.Button != input.ButtonLeft {
		return true
	}
	// The element under the pointer in THIS layout...
	best, area := "", 1<<30
	for k, c := range g.named {
		b, ok := c.(gooey.Bounded)
		if !ok || g.nodes[k] == nil || g.nodes[k].Bounds == nil {
			continue
		}
		rc := b.Bounds()
		if ev.X >= rc.X && ev.X < rc.X+rc.W && ev.Y >= rc.Y && ev.Y < rc.Y+rc.H && rc.W*rc.H < area {
			best, area = k, rc.W*rc.H
		}
	}
	n := g.nodes[best]
	if n == nil {
		return true
	}
	// ...and the same place in the app's: the same offset into the same
	// component, or the same fraction along a colour bar.
	mb := g.named[best].(gooey.Bounded).Bounds()
	ab := *n.Bounds
	dx, dy := ev.X-mb.X, ev.Y-mb.Y
	x, y := ab.X+min(dx, ab.W-1), ab.Y+min(dy, ab.H-1)
	if n.Role == "color" && dx >= pickerLabelW {
		mw := mb.W - pickerLabelW - pickerReadoutW
		aw, _ := n.Hints["barW"].(float64)
		if mw > 1 && dx-pickerLabelW < mw {
			f := float64(dx-pickerLabelW) / float64(mw-1)
			x = ab.X + pickerLabelW + int(f*(aw-1)+0.5)
		}
	}
	if res := gooey_mirror_remote.Click(int32(x), int32(y)); res.IsErr() {
		status = res.Err()
	}
	nudge(g.poke)
	return true
}

// show is called on the UI goroutine once r is the app's tree: this
// client's own focus goes to r, which previews every input, and the
// component the app has focused is marked focused, so it draws with its
// own focused look.
func (r *root) show(app *gooey.App) {
	if c := app.Composer(); c != nil {
		c.Focus().SetFocus(r)
	}
	for k, n := range r.nodes {
		if !n.Focused {
			continue
		}
		if ft, ok := r.named[k].(gooey.FocusTarget); ok {
			ft.SetFocused(true)
		}
	}
}

func nudge(poke chan struct{}) {
	select {
	case poke <- struct{}{}:
	default:
	}
}

var status string

func build(t *node, poke chan struct{}) (*root, error) {
	v := &view{values: map[string]any{}, nodes: map[string]*node{}}
	v.src.WriteString(`<Gooey><VStack Gap="1">`)
	v.draw(t)
	note := "mirror client (WASM in a Rust host): every key and click goes to the app · ctrl+c quits"
	if status != "" {
		note = "error: " + status
	}
	fmt.Fprintf(&v.src, `<Text Style="dim">%s</Text>`, v.text(note))
	v.src.WriteString(`</VStack></Gooey>`)
	ctx := &markup.Context{Values: v.values, Styles: map[string]render.Style{"dim": {Dim: true}}}
	c, err := markup.Build([]byte(v.src.String()), ctx)
	if err != nil {
		return nil, err
	}
	// The app's caret and picker channel, set on the components themselves,
	// so each draws exactly as the app's does. Focus is set in show, once
	// the tree is attached.
	for k, n := range v.nodes {
		comp := ctx.Named[k]
		if comp == nil {
			continue
		}
		if tb, ok := comp.(*components.TextBox); ok && n.Caret != nil {
			tb.SetCaret(*n.Caret)
		}
		if cp, ok := comp.(*components.ColorPicker); ok {
			ch, _ := n.Hints["channel"].(float64)
			for i := 0; i < int(ch); i++ {
				cp.HandleKey(input.Named(input.KeyDown))
			}
		}
	}
	return &root{inner: c, named: ctx.Named, nodes: v.nodes, poke: poke}, nil
}

// Run is the component's wasi:cli/run export: the host calls it, and the
// whole app runs inside the call.
func Run() witTypes.Result[witTypes.Unit, witTypes.Unit] {
	if err := run(); err != nil {
		fmt.Println("mirrorconsole:", err)
		return witTypes.Err[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
	}
	return witTypes.Ok[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
}

func run() error {
	poke := make(chan struct{}, 1)
	fetch := func() (string, *node, error) {
		res := gooey_mirror_remote.Tree()
		if res.IsErr() {
			return "", nil, fmt.Errorf("%s", res.Err())
		}
		var t node
		if err := json.Unmarshal([]byte(res.Ok()), &t); err != nil {
			return "", nil, err
		}
		return res.Ok(), &t, nil
	}
	raw, t, err := fetch()
	if err != nil {
		return err
	}
	first, err := build(t, poke)
	if err != nil {
		return err
	}
	app := gooey.NewApp(gooey.Tree(first))
	app.Post(func() { first.show(app) })

	go func() {
		last := raw
		for {
			select {
			case <-poke:
			case <-time.After(150 * time.Millisecond):
			}
			raw, t, err := fetch()
			if err != nil {
				status = err.Error()
				continue
			}
			if raw == last {
				continue
			}
			last = raw
			app.Post(func() {
				if r, err := build(t, poke); err == nil {
					app.Swap(r)
					app.Post(func() { r.show(app) })
				}
			})
		}
	}()

	err = app.Run(context.Background())
	if _, quit := err.(*gooey.SignalError); quit {
		return nil
	}
	return err
}
