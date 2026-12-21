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
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"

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
	Caret     *int    `json:"caret,omitempty"`
	Selection *[2]int `json:"selection,omitempty"`
	Children  []*node `json:"children,omitempty"`
}

// mirror walks the live tree. UI goroutine only.
func mirror(c gooey.Component, names map[gooey.Component]string, fm *gooey.FocusManager) *node {
	s := gooey.SemanticsOf(c)
	n := &node{Name: names[c], Role: string(s.Role), Label: s.Name, Value: s.Value, States: s.States, Hints: s.Hints}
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
	addr := flag.String("addr", ":8765", "where the web side listens")
	flag.Parse()

	title := prop.NewSource("Order 1042: walnut shelf")
	who := prop.NewSource("ann")
	rush := prop.NewSource(false)
	size := prop.NewSource(1)
	load := prop.NewSource(30)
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
			"Add":   gooey.Command(func() { load.Set(min(100, load.Get()+10)) }),
			"Reset": gooey.Command(func() { load.Set(0) }),
		},
		Styles: map[string]render.Style{},
	}
	app = gooey.NewApp(markup.Page(pageFS, "page.gooey", ctx))
	svc := control.NewService(app, ctx)

	onUI := func(fn func()) {
		done := make(chan struct{})
		app.Post(func() { fn(); close(done) })
		<-done
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(webPage)
	})
	mux.HandleFunc("GET /tree", func(w http.ResponseWriter, _ *http.Request) {
		var tree *node
		onUI(func() {
			c := app.Composer()
			if c == nil || c.Root() == nil {
				return
			}
			names := map[gooey.Component]string{}
			for k, v := range ctx.Named {
				names[v] = k
			}
			tree = mirror(c.Root(), names, c.Focus())
		})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tree)
	})
	// POST /keys {"text": "ab", "gestures": ["tab"]}: into the app's input
	// stream, through the control plane, as if typed in the terminal.
	mux.HandleFunc("POST /keys", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text     string   `json:"text"`
			Gestures []string `json:"gestures"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := svc.SendKeys(req.Text, req.Gestures); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// POST /click {"x": 3, "y": 4}: a press and a release at that cell,
	// through Gooey's own hit testing.
	mux.HandleFunc("POST /click", func(w http.ResponseWriter, r *http.Request) {
		var p struct{ X, Y int }
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, k := range []control.PointerKind{control.PointerPress, control.PointerRelease} {
			if _, err := svc.SendPointer(control.Pointer{Kind: k, X: p.X, Y: p.Y, Button: input.ButtonLeft}); err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sidebyside:", err)
		os.Exit(1)
	}
	go http.Serve(ln, mux)

	if err := app.Run(context.Background()); err != nil {
		gooey.Exit(err)
	}
}
