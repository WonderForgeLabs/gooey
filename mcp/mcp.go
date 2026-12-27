// Package mcp turns a running gooey app into an MCP server: an agent (or
// any Model Context Protocol client) can inspect the live component tree,
// read the screen, drive input, set viewmodel state, and replace the
// page's markup. The automation surface, the accessibility surface and
// the live-edit surface are one protocol.
//
// It is opt-in, and it has no authentication:
//
//	srv, err := mcp.Serve(app, mcp.Options{Context: ctx, PortFile: mcp.UserPortFile("myapp")})
//	defer srv.Close()
//
// The default is a free port on loopback, and PortFile asks for the same
// one after a restart, so a client registered against srv.URL() still
// finds the app. The address is whatever the caller passes — the server
// does not restrict it. Because there is no authentication, binding a
// non-loopback address publishes an unauthenticated remote-control handle
// on the user's terminal to everything that can reach it. That is the
// operator's call to make.
//
// # One path, one model
//
// Every tool is a thin adapter over the root module's control package —
// the same in-process service the gRPC server fronts (issue #112). A
// tool body parses MCP arguments, calls control.Service, and renders the
// result the way this surface has always rendered it; nothing in this
// package touches a component or a property directly. What stays here is
// exactly what is MCP's own: the transport, the tool schemas, the
// argument parsing, and the rendered wording (tool-facing error strings
// name tools — list_values, not ListValues).
//
// # The concurrency rule
//
// This package exists on the wrong side of gooey's central confinement
// rule and knows it. MCP requests arrive on net/http goroutines; the
// property graph is unlocked and confined to the run loop. So no tool
// body ever runs on the goroutine that received the request: every call
// is marshaled through control.Bridge and executed on the UI loop, and
// the result crosses back as plain data. The Tool type is shaped to
// make that structural rather than remembered — a Tool's Run is *defined*
// as running on the UI goroutine, and dispatch is the only thing that
// ever calls it, so a tool cannot be written the wrong way by accident.
//
// The second half of the rule is that nothing here holds a reference to
// the tree between requests. Results are plain maps of copied values,
// never components or property handles: a *prop.Property read from an http
// goroutine after the response went out would be exactly the bug the
// Dispatcher exists to prevent, and a hot reload would have replaced the
// component anyway.
//
// # A nested module
//
// The protocol is the official SDK's, modelcontextprotocol/go-sdk, and
// that SDK brings eight modules with it — jsonschema-go,
// segmentio/{asm,encoding}, uritemplate, golang-jwt, x/{oauth2,time} —
// to a framework whose own graph is golang.org/x/term. So this package
// is a SEPARATE GO MODULE, exactly like handlers/temporal: `go build
// ./...` and `go test ./...` at the repo root skip it, which is the
// mechanical proof that core gooey still builds without any of it. An
// app opts in by requiring github.com/WonderForgeLabs/gooey/mcp.
//
// The SDK derives tool schemas from Go structs by reflection on its
// ergonomic path. That path is not used here — schemas are written out
// (see Tool.Schema) and attached through the explicit
// mcp.Server.AddTool — but the SDK's reflection elsewhere in its own
// machinery is accepted at this protocol boundary. gooey's own
// no-reflection rule is about the framework, and the framework does not
// import this.
package mcp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/markup"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Host is what this server needs from a running app: a way onto the UI
// goroutine, the live composition, and the tree-swap seam. It IS the
// control package's Host — one contract, every transport — and
// *gooey.App implements it.
type Host = control.Host

// Options configure a server.
type Options struct {
	// Addr is the listen address, passed through to net.Listen as given.
	// Default "127.0.0.1:0" (an ephemeral port; read it back from Addr).
	// PortFile makes that the same port after a restart.
	//
	// An MCP client can do anything the keyboard can, and this server has
	// no authentication, so a non-loopback address exposes an
	// unauthenticated control handle to every host that can reach it.
	// Nothing here prevents that; it is the operator's choice.
	Addr string
	// PortFile is where Serve remembers the port it got, so that a client
	// registered against URL still finds the app after a restart.
	// UserPortFile names the usual place. "" remembers nothing, and an
	// Addr with a port of its own neither reads nor writes the file.
	//
	// Serve tries the remembered port first. When that is taken, by a
	// second instance of the app or by anything else, it takes an
	// ephemeral one for this run and leaves the file alone. So of several
	// instances one has the lasting address; to register more, give each
	// its own Addr. Delete the file to be given a new port.
	//
	// It is a convenience and never an error: a file that cannot be read,
	// holds no port or cannot be written costs only the memory.
	PortFile string
	// Context is the markup binding context the app was built against.
	// It supplies the Named element table, the bindable values, the
	// commands, and the environment swap_markup builds against. Without
	// one the name-addressed tools report that the app has no markup
	// context; the tree and screen tools still work.
	Context *markup.Context
	// Timeout bounds how long a tool waits for the UI goroutine. Default
	// 5s. A timeout means the run loop is blocked or not running; it is
	// reported as a tool error, never as a hang.
	Timeout time.Duration
	// Name and Version identify this server to clients.
	Name, Version string
	// Grant scopes this endpoint to one island: every tool reaches the
	// granted subtree and the granted value names, and refuses or
	// narrows everything else (control/grant.go). nil is the HOST's own
	// endpoint — the whole app.
	//
	// The enforcement is not in this package and must not be: it lives
	// in control.Service, which every tool body already calls, so MCP and
	// gRPC cannot drift into two different ideas of what an island is.
	// One path, one model applies to the scope as much as to the verbs.
	Grant *control.Grant
	// OnServeEnd is called once, when the accept loop returns — nil for
	// a clean Close, non-nil for a listener that died. It is how a host
	// learns that the URL it is displaying has stopped being real.
	//
	// IT RUNS ON THE SERVE GOROUTINE, never the UI one, so an
	// implementation that touches the property graph must marshal with
	// Dispatcher.Post. Close waits for it, so it must not call Close or
	// wait for the goroutine that does.
	//
	// There is deliberately no per-request callback:
	// this endpoint is stateless, so a request is not a connection, and
	// a callback per request would invite exactly the live-client
	// indicator that state.go explains cannot exist here.
	OnServeEnd func(error)
}

// Server is a gooey app exposed over MCP.
type Server struct {
	// svc is the shared control-plane service — the same implementation
	// the gRPC server fronts. Its methods are UI-goroutine-only, which is
	// the same contract Tool.Run carries, so tool bodies call it freely.
	svc *control.Service
	// ui is the crossing between http goroutines and the UI goroutine,
	// and it is the only one: every tool call goes through ui.Do.
	ui *control.Bridge

	// sdk is the protocol side: the official SDK's server, which owns
	// the JSON-RPC framing, the handshake and tools/list. Our tools are
	// mirrored onto it by register.
	sdk *mcpsdk.Server

	// served is closed when the accept loop has ended. Nil without Serve.
	served chan struct{}

	// tools is our own inventory, kept for Tools() and sorted by name.
	// Lookup by name is the SDK's job now.
	tools []*Tool

	ln   net.Listener
	http *http.Server

	// state is the accept loop's outcome and requests the cumulative
	// count of requests served. Neither is a session count; state.go
	// explains at length why this server cannot have one.
	state    serveState
	requests atomic.Int64
}

// New builds a server without listening. The zero-network path: tests
// drive Handler directly, and a host that already owns an http.Server
// can mount it wherever it likes — and from then on, who can reach this
// surface is that host's decision alone.
func New(host Host, opts Options) (*Server, error) {
	if host == nil {
		return nil, fmt.Errorf("gooey/mcp: nil host")
	}
	s := &Server{
		svc: control.NewScopedService(host, opts.Context, opts.Grant),
		ui:  control.NewBridge(host.Post, opts.Timeout),
		sdk: newSDKServer(firstNonEmpty(opts.Name, "gooey"), firstNonEmpty(opts.Version, "0.1.0")),
	}
	s.register(s.v1Tools()...)
	return s, nil
}

// Serve starts a server on opts.Addr and returns once it is listening.
// Close shuts it down.
func Serve(host Host, opts Options) (*Server, error) {
	// opts.Addr is used as given. This server has no authentication, so a
	// non-loopback address exposes an unauthenticated control handle;
	// that is the operator's choice, not something this package prevents.
	s, err := New(host, opts)
	if err != nil {
		return nil, err
	}
	ln, err := Listen(opts.Addr, opts.PortFile)
	if err != nil {
		return nil, fmt.Errorf("gooey/mcp: %w", err)
	}
	s.ln = ln
	s.http = &http.Server{Handler: s.Handler()}
	s.state.start()
	// The accept loop's OUTCOME is captured rather than discarded.
	// ErrServerClosed is a clean shutdown and is normalised away, so a
	// non-nil ServeError means the listener died while the app carried
	// on — until this was captured, an app whose MCP endpoint had gone
	// went on advertising a URL that would refuse every connection, with
	// nothing anywhere to say so.
	s.served = make(chan struct{})
	go func() {
		defer close(s.served)
		err := s.http.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		s.state.end(err)
		if opts.OnServeEnd != nil {
			opts.OnServeEnd(err)
		}
	}()
	return s, nil
}

// Addr is the address the server is listening on, empty if it was built
// with New rather than Serve.
func (s *Server) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// URL is the endpoint an MCP client connects to.
func (s *Server) URL() string {
	if s.ln == nil {
		return ""
	}
	return "http://" + s.Addr() + endpointPath
}

// Close stops the server and frees its port. It does not touch the app. It
// returns when the accept loop has ended and OnServeEnd has run.
func (s *Server) Close() error {
	if s.http == nil {
		return nil
	}
	err := s.http.Close()
	// http.Server closes only a listener its accept loop has reached.
	// Usually this is the second close, and its error says just that.
	_ = s.ln.Close()
	<-s.served
	return err
}

// Tools lists the registered tools, sorted by name.
func (s *Server) Tools() []*Tool { return s.tools }

func (s *Server) register(ts ...*Tool) {
	for _, t := range ts {
		s.tools = append(s.tools, t)
		s.bindTool(t)
	}
	sort.Slice(s.tools, func(i, j int) bool { return s.tools[i].Name < s.tools[j].Name })
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
