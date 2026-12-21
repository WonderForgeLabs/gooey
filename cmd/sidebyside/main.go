// sidebyside: one running Gooey app, drawn by two engines at once.
//
// The terminal draws page.gooey with Gooey's own cell renderer. A browser
// at http://<host>:<port>/ draws a MIRROR of the same running app: its live
// component tree's semantics, values, states, focus and hover, read on the
// UI goroutine. The browser edits nothing itself. Every key and click it
// takes goes into the app's one input stream through the control plane
// (control.Service SendKeys and SendPointer), exactly as if it happened in
// the terminal: typing lands where Gooey's focus is, KeyBindings fire,
// Tab moves focus, a click hits whatever Gooey's hit testing finds.
//
// THROWAWAY demo (owner, 2026-12-21: "web and console side by side";
// "all events and bindings"; "it's a mirror of state"; "even the selected
// focus elements"). The browser polls the tree; the real web renderer is
// #600, and the real transport is the runner's gooey:serve export.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

//go:embed page.gooey
var pageFS embed.FS

//go:embed web.html
var webPage []byte

var sizes = []string{"Small", "Medium", "Large"}

// node is one element of the mirrored tree, as the browser draws it.
type node struct {
	Name    string         `json:"name,omitempty"`
	Role    string         `json:"role,omitempty"`
	Label   string         `json:"label,omitempty"`
	Value   any            `json:"value,omitempty"`
	States  gooey.States   `json:"states"`
	Hints   map[string]any `json:"hints,omitempty"`
	Focused bool           `json:"focused,omitempty"`
	Hovered bool           `json:"hovered,omitempty"`
	Bounds  *gooey.Rect    `json:"bounds,omitempty"`
	// Caret and Selection are a TextBox's edit state, in runes, so the
	// browser draws them where Gooey has them.
	Caret *int `json:"caret,omitempty"`
	// Style is the style the app draws this element with, resolved.
	Style     *style  `json:"style,omitempty"`
	Selection *[2]int `json:"selection,omitempty"`
	Children  []*node `json:"children,omitempty"`
}

// style is a resolved render.Style; a colour is "#rrggbb", or empty for
// the terminal's default.
type style struct {
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Dim       bool   `json:"dim,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Reverse   bool   `json:"reverse,omitempty"`
}

func hexOf(c render.Color) string {
	if !c.Set {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// styleOf is the resolved style of the components that carry one.
func styleOf(c gooey.Component) *style {
	var p *prop.Property[render.Style]
	switch x := c.(type) {
	case *components.Text:
		p = x.Style
	case *components.Button:
		p = x.Style
	case *components.Checkbox:
		p = x.Style
	case *components.Border:
		p = x.Style
	}
	if p == nil {
		return nil
	}
	st := p.Get()
	if st == (render.Style{}) {
		return nil
	}
	return &style{Fg: hexOf(st.Fg), Bg: hexOf(st.Bg), Bold: st.Bold, Dim: st.Dim, Underline: st.Underline, Reverse: st.Reverse}
}

// mirror walks the live tree. UI goroutine only.
func mirror(c gooey.Component, names map[gooey.Component]string, fm *gooey.FocusManager) *node {
	s := gooey.SemanticsOf(c)
	n := &node{Name: names[c], Role: string(s.Role), Label: s.Name, Value: s.Value, States: s.States, Hints: s.Hints}
	n.Style = styleOf(c)
	n.Focused = fm.Focused() == c
	n.Hovered = fm.Hovered() == c
	if b, ok := c.(gooey.Bounded); ok {
		r := b.Bounds()
		n.Bounds = &r
	}
	if tb, ok := c.(*components.TextBox); ok {
		at := tb.Caret()
		n.Caret = &at
		if lo, hi, ok := tb.Selection(); ok {
			n.Selection = &[2]int{lo, hi}
		}
	}
	if ct, ok := c.(gooey.Container); ok {
		for _, ch := range ct.ChildComponents() {
			if ch != nil {
				n.Children = append(n.Children, mirror(ch, names, fm))
			}
		}
	}
	return n
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "where the web side listens (0.0.0.0:8765 for the LAN)")
	flag.Parse()

	title := prop.NewSource("Order 1042: walnut shelf")
	who := prop.NewSource("ann")
	rush := prop.NewSource(false)
	size := prop.NewSource(1)
	load := prop.NewSource(30)
	accent := prop.NewSource(render.RGB(240, 160, 32))
	var app *gooey.App
	ctx := &markup.Context{
		Values: map[string]any{
			"Title": title, "Who": who, "Rush": rush, "Size": size, "Load": load,
			"SizeName": prop.NewComputed(func() string { return sizes[min(max(size.Get(), 0), len(sizes)-1)] }),
			"RushNote": prop.NewComputed(func() string {
				if rush.Get() {
					return " · rush"
				}
				return ""
			}),
			"Accent":     accent,
			"AccentHex":  prop.NewComputed(func() string { return hexOf(accent.Get()) }),
			"TitleStyle": prop.NewComputed(func() render.Style { return render.Style{Fg: accent.Get(), Bold: true} }),
			"Add":        gooey.Command(func() { load.Set(min(100, load.Get()+10)) }),
			"Reset":      gooey.Command(func() { load.Set(0) }),
		},
		Styles: map[string]render.Style{
			"dim":  {Fg: render.RGB(140, 136, 160)},
			"good": {Fg: render.RGB(90, 200, 140)},
		},
	}
	// The web side's address, with a token made for this run. Every request
	// must carry the token; the console shows the URL.
	var tok [16]byte
	if _, err := rand.Read(tok[:]); err != nil {
		fmt.Fprintln(os.Stderr, "sidebyside:", err)
		os.Exit(1)
	}
	token := hex.EncodeToString(tok[:])
	webURL := prop.NewSource("")
	ctx.Values["WebURL"] = webURL

	app = gooey.NewApp(markup.Page(pageFS, "page.gooey", ctx))
	svc := control.NewService(app, ctx)
	// Every control-plane call and every tree read runs on the UI
	// goroutine through the bridge, which also turns a panic into an error.
	bridge := control.NewBridge(app.Post, 0)

	mux := http.NewServeMux()
	// guard refuses a request without this run's token, and a POST that is
	// not JSON from this page's own origin.
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			t := r.URL.Query().Get("t")
			if t == "" {
				t = r.Header.Get("X-Token")
			}
			if subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 {
				http.Error(w, "missing or wrong token: open the URL the console shows", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPost {
				if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
					http.Error(w, "JSON only", http.StatusUnsupportedMediaType)
					return
				}
				if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
					http.Error(w, "cross-origin request refused", http.StatusForbidden)
					return
				}
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /{$}", guard(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(webPage)
	}))
	mux.HandleFunc("GET /tree", guard(func(w http.ResponseWriter, _ *http.Request) {
		var tree *node
		err := bridge.Do(func() error {
			c := app.Composer()
			if c == nil || c.Root() == nil {
				return nil
			}
			names := map[gooey.Component]string{}
			for k, v := range ctx.Named {
				names[v] = k
			}
			tree = mirror(c.Root(), names, c.Focus())
			return nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tree)
	}))
	// POST /keys {"text": "ab", "gestures": ["tab"]}: into the app's input
	// stream, through the control plane, as if typed in the terminal.
	mux.HandleFunc("POST /keys", guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text     string   `json:"text"`
			Gestures []string `json:"gestures"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		err := bridge.Do(func() error {
			_, err := svc.SendKeys(req.Text, req.Gestures)
			return err
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// POST /click {"x": 3, "y": 4}: a press and a release at that cell,
	// through Gooey's own hit testing.
	mux.HandleFunc("POST /click", guard(func(w http.ResponseWriter, r *http.Request) {
		var p struct{ X, Y int }
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		err := bridge.Do(func() error {
			for _, k := range []control.PointerKind{control.PointerPress, control.PointerRelease} {
				if _, err := svc.SendPointer(control.Pointer{Kind: k, X: p.X, Y: p.Y, Button: input.ButtonLeft}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sidebyside:", err)
		os.Exit(1)
	}
	go http.Serve(ln, mux)
	host := ln.Addr().String()
	if strings.HasPrefix(host, "0.0.0.0:") || strings.HasPrefix(host, "[::]:") {
		if h, err := os.Hostname(); err == nil {
			host = h + host[strings.LastIndex(host, ":"):]
		}
	}
	webURL.Set("web side: http://" + host + "/?t=" + token)

	if err := app.Run(context.Background()); err != nil {
		gooey.Exit(err)
	}
}
