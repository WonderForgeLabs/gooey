// sidebyside: one Gooey document, drawn by two engines at once.
//
// The terminal draws page.gooey with Gooey's own cell renderer. A browser
// draws the same document's semantic tree (the served-UI backend, serve),
// from http://<host>:<port>/. Both act on one state: a click in the
// browser changes the terminal, a key in the terminal changes the browser.
//
// THROWAWAY demo (owner, 2026-12-21: "i'd love to see web and console side
// by side"). The web page re-opens a serve session from the current state
// on every poll, because pushing host changes into a live session is
// #613, not built yet; the real web renderer is #600.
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
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/serve"
)

//go:embed page.gooey
var pageFS embed.FS

var page, _ = pageFS.ReadFile("page.gooey")

//go:embed web.html
var webPage []byte

// state is the one model both engines show. Its properties belong to the
// terminal app's UI goroutine; everything else reaches them through Post.
type state struct {
	title, who, status *prop.Property[string]
	rush               *prop.Property[bool]
	size, load         *prop.Property[int]
}

func newState() *state {
	return &state{
		title:  prop.NewSource("Order 1042: walnut shelf"),
		who:    prop.NewSource("ann"),
		status: prop.NewSource("ready"),
		rush:   prop.NewSource(false),
		size:   prop.NewSource(1),
		load:   prop.NewSource(30),
	}
}

// command runs a serve:Command from either engine. UI goroutine only.
func (s *state) command(name, from string) {
	switch name {
	case "add":
		s.load.Set(min(100, s.load.Get()+10))
	case "reset":
		s.load.Set(0)
	}
	s.status.Set(fmt.Sprintf("%s pressed %q", from, name))
}

// values is the state as a serve Surface takes it. UI goroutine only.
func (s *state) values() map[string]any {
	return map[string]any{
		"Title": s.title.Get(), "Who": s.who.Get(), "Status": s.status.Get(),
		"Rush": s.rush.Get(), "Size": s.size.Get(), "Load": s.load.Get(),
	}
}

// set writes a value the browser set on the node with this name.
func (s *state) set(name, v string) error {
	switch name {
	case "rush":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		s.rush.Set(b)
	case "size":
		n, err := strconv.Atoi(v)
		if err != nil {
			return err
		}
		s.size.Set(n)
	case "who":
		s.who.Set(v)
	default:
		return fmt.Errorf("no settable node %q", name)
	}
	s.status.Set(fmt.Sprintf("browser set %s to %q", name, v))
	return nil
}

func main() {
	addr := flag.String("addr", ":8765", "where the web side listens")
	flag.Parse()

	st := newState()
	var app *gooey.App

	terminalCommand := markup.HandlerFunc(func(c *markup.Call) (gooey.Command, error) {
		if c.Fn != "Command" || len(c.Args) < 1 {
			return nil, fmt.Errorf("serve:Command takes a name")
		}
		name := c.Args[0]
		return func() { st.command(name.String(), "terminal") }, nil
	})
	ctx := &markup.Context{
		Values: map[string]any{
			"Title": st.title, "Who": st.who, "Status": st.status,
			"Rush": st.rush, "Size": st.size, "Load": st.load,
		},
		Styles:    map[string]render.Style{},
		Providers: map[string]markup.HandlerProvider{serve.ServeURI: terminalCommand},
	}
	app = gooey.NewApp(markup.Page(pageFS, "page.gooey", ctx))
	// serve:Command results land on the UI goroutine through the app's own
	// dispatcher; the page is built when Run starts, after this.
	ctx.Dispatcher = app.Dispatcher()

	// onUI runs fn on the terminal app's UI goroutine and waits for it.
	onUI := func(fn func()) {
		done := make(chan struct{})
		app.Post(func() { fn(); close(done) })
		<-done
	}

	// open builds a serve session from the current state.
	open := func(onCommand func(string)) (*serve.Session, error) {
		var vals map[string]any
		onUI(func() { vals = st.values() })
		return serve.Open(
			serve.Surface{ID: "order", Kind: serve.KindPage, Markup: page, Values: vals},
			serve.Hello{Client: "sidebyside-web", RoleSetVersion: serve.RoleSetVersion},
			serve.Config{OnCommand: func(_, name string, _ []string) error {
				onCommand(name)
				return nil
			}},
		)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(webPage)
	})
	mux.HandleFunc("GET /tree", func(w http.ResponseWriter, _ *http.Request) {
		s, err := open(func(string) {})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer s.Close()
		tree, rev := s.Snapshot()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"revision": rev, "tree": tree})
	})
	// POST /act {"node": id, "name": node name, "invoke": "Click"} or
	// {"node": id, "name": node name, "value": "..."}. The session checks
	// the act against the tree (a node that has no such action, a value
	// that does not parse); the terminal state then takes it.
	mux.HandleFunc("POST /act", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Node, Name, Invoke string
			Value              *string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var commands []string
		s, err := open(func(name string) { commands = append(commands, name) })
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer s.Close()
		_, rev := s.Snapshot()
		if _, err := s.Apply(serve.Act{SurfaceID: "order", RevisionSeen: rev, NodeID: req.Node, Invoke: req.Invoke, SetValue: req.Value}); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		var serr error
		onUI(func() {
			for _, c := range commands {
				st.command(c, "browser")
			}
			if req.Value != nil {
				serr = st.set(markupName(req.Node), *req.Value)
			}
		})
		if serr != nil {
			http.Error(w, serr.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sidebyside:", err)
		os.Exit(1)
	}
	go http.Serve(ln, mux)
	st.status.Set("web side on " + ln.Addr().String() + " — open it in a browser")

	if err := app.Run(context.Background()); err != nil {
		gooey.Exit(err)
	}
}

// markupName is the Name="…" a node's ID ends with: "r/n:order/0/n:rush"
// is "rush".
func markupName(id string) string {
	if i := strings.LastIndex(id, "n:"); i >= 0 {
		return id[i+2:]
	}
	return id
}
