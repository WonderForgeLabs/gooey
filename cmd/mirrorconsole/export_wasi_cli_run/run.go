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

// target is where a click on a drawn element lands in the app's layout. A
// bar target maps the click's fraction across this client's bar onto the
// app's bar (x0, w) on row y.
type target struct {
	x, y int
	bar  bool
	x0   int
	w    int
	barW int // this client's bar width, in cells
}

func parseHex(h string) render.Color {
	var r, g, b uint8
	if _, err := fmt.Sscanf(h, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return render.Color{}
	}
	return render.RGB(r, g, b)
}

// own registers the app's style for n under a fresh name and returns it,
// or base when the app gives n no style.
func (v *view) own(n *node, base string) string {
	if n.Focused || n.Style == nil {
		return style(n, base)
	}
	v.n++
	k := fmt.Sprintf("s%d", v.n)
	st := n.Style
	v.styles[k] = render.Style{Fg: parseHex(st.Fg), Bg: parseHex(st.Bg), Bold: st.Bold, Dim: st.Dim, Underline: st.Underline, Reverse: st.Reverse}
	return k
}

// view is one built screen: the markup, its values, and the click target
// of each named element.
type view struct {
	src     strings.Builder
	values  map[string]any
	styles  map[string]render.Style
	targets map[string]target
	n       int
}

func (v *view) text(s string) string {
	v.n++
	k := fmt.Sprintf("t%d", v.n)
	v.values[k] = s
	return "{{." + k + "}}"
}

func (v *view) name(t *target) string {
	v.n++
	k := fmt.Sprintf("n%d", v.n)
	if t != nil {
		v.targets[k] = *t
	}
	return k
}

func center(b *rect) *target {
	if b == nil {
		return nil
	}
	return &target{x: b.X + b.W/2, y: b.Y + b.H/2}
}

func style(n *node, base string) string {
	if n.Focused {
		return base + "-focus"
	}
	return base
}

// draw writes the markup for n. Every element is a display element: this
// client has nothing focusable of its own, because focus is the app's.
func (v *view) draw(n *node) {
	w := &v.src
	switch n.Role {
	case "stack":
		tag := "VStack"
		if n.Hints["axis"] == "horizontal" {
			tag = "HStack"
		}
		gap := 0
		if g, ok := n.Hints["gap"].(float64); ok {
			gap = int(g)
		}
		fmt.Fprintf(w, "<%s Gap=\"%d\">", tag, gap)
		for _, c := range n.Children {
			v.draw(c)
		}
		fmt.Fprintf(w, "</%s>", tag)
	case "group":
		fmt.Fprintf(w, `<Border Title="%s" Style="frame"><VStack Gap="1">`, v.text(n.Label))
		for _, c := range n.Children {
			v.draw(c)
		}
		w.WriteString("</VStack></Border>")
	case "text":
		s := n.Label
		if str, ok := n.Value.(string); ok && str != "" {
			s = str
		}
		st := "plain"
		if n.Name == "hint" || n.Name == "url" {
			st = "dim"
		}
		fmt.Fprintf(w, `<Text Name="%s" Style="%s">%s</Text>`, v.name(center(n.Bounds)), v.own(n, st), v.text(s))
	case "color":
		// The app's picker: a row per channel, a bar of this client's own
		// width, the selected channel marked; then a swatch of the colour.
		const barW = 24
		ch, _ := n.Hints["channel"].(float64)
		labelW, _ := n.Hints["labelW"].(float64)
		appBarW, _ := n.Hints["barW"].(float64)
		w.WriteString(`<VStack Gap="0">`)
		for i, name := range []string{"r", "g", "b"} {
			val, _ := n.Hints[name].(float64)
			fill := int(val) * barW / 255
			bar := strings.Repeat("█", fill) + strings.Repeat("░", barW-fill)
			c := [3]uint8{}
			c[i] = uint8(val)
			v.n++
			k := fmt.Sprintf("s%d", v.n)
			v.styles[k] = render.Style{Fg: render.RGB(max(c[0], 40), max(c[1], 40), max(c[2], 40))}
			label := strings.ToUpper(name) + " "
			lst := "dim"
			if int(ch) == i {
				lst = "plain-focus"
				if !n.Focused {
					lst = "plain"
				}
			}
			var t *target
			if n.Bounds != nil {
				t = &target{bar: true, x0: n.Bounds.X + int(labelW), w: int(appBarW), y: n.Bounds.Y + i, barW: barW}
			}
			fmt.Fprintf(w, `<HStack Gap="0"><Text Style="%s">%s</Text><Text Name="%s" Style="%s">%s</Text><Text Style="dim">%s</Text></HStack>`,
				lst, v.text(label), v.name(t), k, v.text(bar), v.text(fmt.Sprintf(" %3d", int(val))))
		}
		hex, _ := n.Value.(string)
		v.n++
		sw := fmt.Sprintf("s%d", v.n)
		v.styles[sw] = render.Style{Bg: parseHex(hex)}
		fmt.Fprintf(w, `<HStack Gap="1"><Text Style="%s">%s</Text><Text Style="dim">%s</Text></HStack>`, sw, v.text(strings.Repeat(" ", 12)), v.text(hex))
		w.WriteString(`</VStack>`)
	case "check":
		box := "[ ]"
		if n.States["Checked"] == true {
			box = "[x]"
		}
		fmt.Fprintf(w, `<Text Name="%s" Style="%s">%s</Text>`, v.name(center(n.Bounds)), v.own(n, "plain"), v.text(box+" "+n.Label))
	case "choice":
		w.WriteString(`<HStack Gap="0">`)
		opts, _ := n.Hints["options"].([]any)
		sel := -1
		if f, ok := n.Value.(float64); ok {
			sel = int(f)
		}
		x := 0
		if n.Bounds != nil {
			x = n.Bounds.X
		}
		for i, o := range opts {
			label := fmt.Sprint(o)
			st := "opt"
			if i == sel {
				st = "opt-on"
			}
			if n.Focused {
				st += "-focus"
			}
			// The app draws " A │ B │ C": the middle of option i's cells.
			var t *target
			if n.Bounds != nil {
				t = &target{x: x + 1 + len(label)/2, y: n.Bounds.Y}
			}
			fmt.Fprintf(w, `<Text Name="%s" Style="%s">%s</Text>`, v.name(t), st, v.text(" "+label+" "))
			if i < len(opts)-1 {
				fmt.Fprintf(w, `<Text Style="dim">%s</Text>`, v.text("│"))
			}
			x += len(label) + 3
		}
		w.WriteString(`</HStack>`)
	case "field":
		s, _ := n.Value.(string)
		r := []rune(s)
		shown := s
		if n.Focused {
			at := len(r)
			if n.Caret != nil {
				at = min(max(*n.Caret, 0), len(r))
			}
			if n.Selection != nil {
				lo, hi := min(max(n.Selection[0], 0), len(r)), min(max(n.Selection[1], 0), len(r))
				shown = string(r[:lo]) + "[" + string(r[lo:hi]) + "]" + string(r[hi:])
			} else {
				shown = string(r[:at]) + "▏" + string(r[at:])
			}
		}
		fmt.Fprintf(w, `<Text Name="%s" Style="%s">%s</Text>`, v.name(center(n.Bounds)), style(n, "field"), v.text(" "+shown+" "))
	case "progress":
		pct := 0
		if f, ok := n.Value.(float64); ok {
			pct = int(f)
		}
		k := fmt.Sprintf("p%d", v.n+1)
		v.n++
		v.values[k] = prop.NewSource(pct)
		fmt.Fprintf(w, `<ProgressBar Value="{{.%s}}"/>`, k)
	case "button":
		fmt.Fprintf(w, `<Text Name="%s" Style="%s">%s</Text>`, v.name(center(n.Bounds)), style(n, "btn"), v.text("[ "+n.Label+" ]"))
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

var styles = map[string]render.Style{
	"plain":        {},
	"dim":          {Fg: render.RGB(140, 136, 160)},
	"frame":        {Fg: render.RGB(120, 90, 220)},
	"plain-focus":  {Fg: render.RGB(240, 160, 32), Bold: true},
	"dim-focus":    {Fg: render.RGB(240, 160, 32)},
	"btn":          {Fg: render.RGB(150, 120, 255), Bold: true},
	"btn-focus":    {Fg: render.RGB(20, 18, 28), Bg: render.RGB(240, 160, 32), Bold: true},
	"field":        {Fg: render.RGB(230, 228, 240), Bg: render.RGB(48, 44, 60)},
	"field-focus":  {Fg: render.RGB(255, 255, 255), Bg: render.RGB(70, 60, 110), Bold: true},
	"opt":          {Fg: render.RGB(200, 198, 210)},
	"opt-on":       {Fg: render.RGB(255, 255, 255), Bg: render.RGB(108, 76, 224), Bold: true},
	"opt-focus":    {Fg: render.RGB(240, 160, 32)},
	"opt-on-focus": {Fg: render.RGB(20, 18, 28), Bg: render.RGB(240, 160, 32), Bold: true},
}

// root holds the drawn screen and takes every key and click for the app.
type root struct {
	gooey.Base
	inner   gooey.Component
	named   map[string]gooey.Component
	targets map[string]target
	poke    chan struct{}
}

func (r *root) Measure(avail gooey.Size) gooey.Size { return r.inner.Measure(avail) }
func (r *root) Arrange(b gooey.Rect)                { r.Base.Arrange(b); r.inner.Arrange(b) }
func (r *root) Render(*gooey.Frame)                 {}
func (r *root) ChildComponents() []gooey.Component  { return []gooey.Component{r.inner} }
func (r *root) AcceptsFocus() bool                  { return true }

func (r *root) HandleKey(ev input.KeyEvent) bool {
	if ev.Key == input.KeyRune && ev.Rune == 'c' && ev.Mods == input.ModCtrl {
		return false // ctrl+c quits this client, it is not sent
	}
	if res := gooey_mirror_remote.Keys([]string{ev.String()}); res.IsErr() {
		status = res.Err()
	}
	r.nudge()
	return true
}

func (r *root) HandleMouse(ev input.MouseEvent) bool {
	if ev.Kind != input.MousePress || ev.Button != input.ButtonLeft {
		return true
	}
	// The element under the pointer in THIS layout, then its place in the
	// app's layout.
	best, area := "", 1<<30
	for k, c := range r.named {
		b, ok := c.(gooey.Bounded)
		if !ok {
			continue
		}
		rc := b.Bounds()
		if ev.X >= rc.X && ev.X < rc.X+rc.W && ev.Y >= rc.Y && ev.Y < rc.Y+rc.H && rc.W*rc.H < area {
			if _, ok := r.targets[k]; ok {
				best, area = k, rc.W*rc.H
			}
		}
	}
	if t, ok := r.targets[best]; ok {
		x, y := t.x, t.y
		if t.bar {
			rc := r.named[best].(gooey.Bounded).Bounds()
			f := float64(ev.X-rc.X) / float64(max(1, t.barW-1))
			x, y = t.x0+int(f*float64(max(0, t.w-1))+0.5), t.y
		}
		if res := gooey_mirror_remote.Click(int32(x), int32(y)); res.IsErr() {
			status = res.Err()
		}
		r.nudge()
	}
	return true
}

func (r *root) nudge() {
	select {
	case r.poke <- struct{}{}:
	default:
	}
}

var status string

func build(t *node, poke chan struct{}) (*root, error) {
	v := &view{values: map[string]any{}, styles: map[string]render.Style{}, targets: map[string]target{}}
	for k, st := range styles {
		v.styles[k] = st
	}
	v.src.WriteString(`<Gooey><VStack Gap="1">`)
	v.draw(t)
	note := "mirror client (WASM in a Rust host): every key and click goes to the app · ctrl+c quits"
	if status != "" {
		note = "error: " + status
	}
	fmt.Fprintf(&v.src, `<Text Style="dim">%s</Text>`, v.text(note))
	v.src.WriteString(`</VStack></Gooey>`)
	ctx := &markup.Context{Values: v.values, Styles: v.styles}
	c, err := markup.Build([]byte(v.src.String()), ctx)
	if err != nil {
		return nil, err
	}
	return &root{inner: c, named: ctx.Named, targets: v.targets, poke: poke}, nil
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
