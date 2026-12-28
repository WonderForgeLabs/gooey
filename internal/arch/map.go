// Package arch is gooey's architecture as a table that tests read.
//
// Parts (this file) names each part of the tree, the packages in it, what it
// may import and the page that describes it. The tests of this package read
// every Go file in the tree, nested modules included, and fail when the code
// and the table disagree. The tables and the map in docs/architecture are
// written from the same table, so the docs cannot disagree with it either:
//
//	go test ./internal/arch -update
//
// To change the architecture, change the table. The diff then shows the new
// edge to a reviewer, which is the point: an import that nobody decided on is
// a red test, not a surprise.
package arch

// Layer is a row of the map. A part may import its own row and the rows below
// it, never one above.
type Layer int

const (
	Foundations Layer = iota
	Core
	Components
	Markup
	Services
	Edges
	Programs
)

// Layers describes each layer, lowest first.
var Layers = []struct {
	Layer Layer
	Name  string
	What  string
}{
	{Foundations, "Foundations", "one job each, and nothing about components"},
	{Core, "Core", "the contracts and the runtime"},
	{Components, "Components", "the built-in components, with no privilege an app's own lack"},
	{Markup, "Markup", "XML to a tree of components"},
	{Services, "Services", "what an app opts into: behavior for a page, drawing, and the calls a client may make"},
	{Edges, "Edges", "wires and hosts: what carries those calls in, and what runs gooey elsewhere"},
	{Programs, "Programs", "apps, commands, demos and examples. Nothing imports them"},
}

// Part is one box on the map.
type Part struct {
	Name  string
	Layer Layer
	What  string

	// Dirs are its package directories from the repo root. "x/..." is x and
	// everything below it. The longest match decides, so "mcp/cmd/..." takes
	// a package away from "mcp/...".
	Dirs []string

	// Uses are the parts it may import. Programs may import every part, so
	// theirs is empty.
	Uses []string

	// ThirdParty are the import path prefixes from outside the tree that it
	// may use. This is where "heavy dependencies live in nested modules" is
	// decided: see docs/specs/2026-08-10-pack-distribution.md.
	ThirdParty []string

	// ForTests are the ones that only its tests may use.
	ForTests []string

	// Powers are the standard packages it may use that reach the machine or
	// the network (see powers). "net" allows net/http too.
	Powers []string

	// Only are imports that one package of the part needs and the others may
	// not have.
	Only []Exception

	// Page is the page that describes it, by its name in Pages.
	Page string
}

// Exception allows one package one more import, and says why.
type Exception struct {
	Dir    string
	Import string // a part's name, or an import path
	Why    string
}

// Parts is the map.
var Parts = []Part{
	{
		Name: "prop", Layer: Foundations, Page: "properties",
		What: "the property graph: lazy values that know who read them",
		Dirs: []string{"prop"},
	},
	{
		Name: "input", Layer: Foundations, Page: "input",
		What: "key, mouse and paste events, and the decoder that makes them from bytes",
		Dirs: []string{"input"},
	},
	{
		Name: "render", Layer: Foundations, Page: "rendering",
		What:       "the cell buffer, display width, and the ANSI that puts a frame on screen",
		Dirs:       []string{"render", "internal/clusterseam"},
		ThirdParty: []string{"github.com/rivo/uniseg"},
	},
	{
		Name: "graphics", Layer: Foundations, Page: "rendering",
		What:       "pictures on a terminal: kitty, sixel, iTerm2, and half blocks in cells",
		Dirs:       []string{"graphics", "graphics/internal/encoderfixture"},
		Uses:       []string{"render"},
		ThirdParty: []string{"golang.org/x/image"},
	},
	{
		Name: "term", Layer: Foundations, Page: "input",
		What:       "the terminal: raw mode, its size and what it can do",
		Dirs:       []string{"term"},
		Uses:       []string{"input", "render"},
		ThirdParty: []string{"golang.org/x/term"},
	},
	{
		Name: "imaging", Layer: Foundations, Page: "imaging",
		What:       "the registry of image file formats",
		Dirs:       []string{"imaging"},
		ThirdParty: []string{"golang.org/x/image"},
	},
	{
		Name: "format", Layer: Foundations, Page: "forms",
		What: "values as text: sizes, counts, durations, relative times",
		Dirs: []string{"format"},
		Uses: []string{"prop"},
	},
	{
		Name: "validate", Layer: Foundations, Page: "forms",
		What: "form rules, as computed properties",
		Dirs: []string{"validate"},
		Uses: []string{"prop"},
	},
	{
		Name: "settings", Layer: Foundations, Page: "forms",
		What: "one JSON document of settings, as bindable properties",
		Dirs: []string{"settings"},
		Uses: []string{"prop"},
	},
	{
		Name: "host", Layer: Foundations, Page: "hosts",
		What:   "the calls gooey makes into the program that runs it",
		Dirs:   []string{"host"},
		Powers: []string{"os/exec"},
	},
	{
		Name: "leak", Layer: Foundations, Page: "building",
		What: "a test helper that finds goroutines left running",
		Dirs: []string{"leak"},
	},
	{
		Name: "viewport", Layer: Foundations, Page: "control",
		What: "the one hook the control plane needs to resize a running app",
		Dirs: []string{"internal/viewport"},
	},

	{
		Name: "core", Layer: Core, Page: "composition",
		What:     "package gooey: components, layout, the Composer, input routing, App",
		Dirs:     []string{"."},
		Uses:     []string{"graphics", "input", "prop", "render", "term", "viewport"},
		Powers:   []string{"os/exec"},
		ForTests: []string{"gopkg.in/yaml.v3"},
	},

	{
		Name: "components", Layer: Components, Page: "components",
		What:   "text, buttons, lists, grids, menus, tabs, toasts and the rest",
		Dirs:   []string{"components"},
		Uses:   []string{"core", "graphics", "imaging", "input", "prop", "render"},
		Powers: []string{"os/exec"},
	},

	{
		Name: "markup", Layer: Markup, Page: "markup",
		What:   "the loader, bindings, controls, declared properties, styles, and the two kinds of namespace",
		Dirs:   []string{"markup", "markup/internal/catalogen"},
		Uses:   []string{"components", "core", "imaging", "input", "prop", "render", "validate"},
		Powers: []string{"os/exec"},
	},

	{
		Name: "pack logic", Layer: Services, Page: "handlers",
		What: "what a pack computes, as functions on text. The native pack and the WASM pack share it",
		Dirs: []string{
			"handlers/pure", "handlers/env/envcore", "handlers/exec/execcore", "handlers/fs/fscore",
			"handlers/net/netcore", "handlers/sets/setscore", "handlers/str/strcore",
		},
		Only: []Exception{
			{"handlers/sets/setscore", "core", "sets:Group expands gooey.AllowGroups, the framework's own names"},
			{"handlers/str/strcore", "render", "padding and cutting count columns, not runes"},
			{"handlers/net/netcore", "net/http", "it builds the request. The caller brings the client that sends it"},
			{"handlers/exec/execcore", "github.com/itchyny/gojq", "a command's JSON output goes through a jq filter"},
		},
	},
	{
		Name: "handlers", Layer: Services, Page: "handlers",
		What: "the packs an app can register with no heavy dependency: net, fs, env, str, sets, prop",
		Dirs: []string{
			"handlers/env", "handlers/fs", "handlers/net", "handlers/prop", "handlers/sets",
			"handlers/str", "handlers/pure/purenative",
		},
		Uses: []string{"core", "markup", "pack logic", "prop"},
		Only: []Exception{
			{"handlers/net", "net/http", "net:Get sends the request"},
		},
	},
	{
		Name: "handlers/exec", Layer: Services, Page: "handlers",
		What:       "commands from an allowlist, for a page to run",
		Dirs:       []string{"handlers/exec"},
		Uses:       []string{"core", "markup", "pack logic"},
		ThirdParty: []string{"github.com/itchyny/gojq"},
		Powers:     []string{"os/exec"},
	},
	{
		Name: "handlers/temporal", Layer: Services, Page: "handlers",
		What:       "Temporal workflows and activities, for a page to start",
		Dirs:       []string{"handlers/temporal"},
		Uses:       []string{"core", "markup"},
		ThirdParty: []string{"go.temporal.io"},
		ForTests:   []string{"google.golang.org/grpc", "google.golang.org/protobuf"},
	},
	{
		Name: "packs/temporal-*", Layer: Services, Page: "handlers",
		What: "activities over Temporal's own API, one module per domain. They know nothing of gooey",
		Dirs: []string{
			"packs/temporal-batch", "packs/temporal-history", "packs/temporal-namespace",
			"packs/temporal-operator", "packs/temporal-schedule", "packs/temporal-taskqueue",
			"packs/temporal-visibility", "packs/temporal-workflow",
		},
		ThirdParty: []string{"go.temporal.io", "google.golang.org/protobuf"},
		ForTests:   []string{"google.golang.org/grpc"},
	},
	{
		Name: "imagefmt/svg", Layer: Services, Page: "imaging",
		What:       "SVG files, for apps that ask for them",
		Dirs:       []string{"imagefmt/svg"},
		Uses:       []string{"imaging"},
		ThirdParty: []string{"github.com/srwiley"},
	},
	{
		Name: "paint", Layer: Services, Page: "imaging",
		What:       "2D drawing into pictures",
		Dirs:       []string{"paint"},
		Uses:       []string{"render"},
		ThirdParty: []string{"github.com/fogleman/gg"},
	},
	{
		Name: "paint/shapes", Layer: Services, Page: "imaging",
		What:       "drawn shapes as markup elements",
		Dirs:       []string{"paint/shapes"},
		Uses:       []string{"core", "graphics", "markup", "paint", "render"},
		ThirdParty: []string{"github.com/fogleman/gg"},
	},
	{
		Name: "control", Layer: Services, Page: "control",
		What: "every call a client may make on a running app, once",
		Dirs: []string{"control"},
		Uses: []string{"components", "core", "imaging", "input", "markup", "prop", "render", "viewport"},
	},
	{
		Name: "serve", Layer: Services, Page: "serving",
		What: "a page as a tree of roles, and sessions that apply a client's acts",
		Dirs: []string{"serve"},
		Uses: []string{"components", "core", "markup", "prop", "render"},
	},

	{
		Name: "contracts", Layer: Edges, Page: "control",
		What:       "Go code generated from proto/",
		Dirs:       []string{"grpc/gen/..."},
		ThirdParty: []string{"google.golang.org/grpc", "google.golang.org/protobuf"},
	},
	{
		Name: "grpc", Layer: Edges, Page: "control",
		What:       "control and serve, over gRPC",
		Dirs:       []string{"grpc"},
		Uses:       []string{"contracts", "control", "core", "imaging", "input", "markup", "render", "serve"},
		ThirdParty: []string{"google.golang.org/grpc", "google.golang.org/protobuf"},
		Powers:     []string{"net"},
	},
	{
		Name: "grpc/web", Layer: Edges, Page: "serving",
		What:       "a served page over HTTP, and the page that draws it",
		Dirs:       []string{"grpc/web"},
		Uses:       []string{"contracts"},
		ThirdParty: []string{"connectrpc.com/connect", "google.golang.org/grpc"},
		Powers:     []string{"net/http"},
	},
	{
		Name: "mcp", Layer: Edges, Page: "control",
		What:       "control, over the Model Context Protocol",
		Dirs:       []string{"mcp"},
		Uses:       []string{"control", "core", "imaging", "input", "markup", "render"},
		ThirdParty: []string{"github.com/modelcontextprotocol/go-sdk"},
		Powers:     []string{"net"},
	},
	{
		Name: "serve/browser", Layer: Edges, Page: "serving",
		What:   "serve, inside the web page itself",
		Dirs:   []string{"serve/browser"},
		Uses:   []string{"core", "serve"},
		Powers: []string{"syscall/js"},
	},
	{
		Name: "hosts/player", Layer: Edges, Page: "hosts",
		What: "gooey as a WebAssembly component that plays a .gooey file",
		Dirs: []string{"hosts/player/..."},
		Uses: []string{
			"components", "control", "core", "graphics", "handlers", "host", "imaging",
			"input", "markup", "prop", "render", "term",
		},
		ThirdParty: []string{"go.bytecodealliance.org/pkg"},
	},
	{
		Name: "hosts/packs", Layer: Edges, Page: "wasm",
		What:       "the packs a page can load as WebAssembly components",
		Dirs:       []string{"hosts/packs/..."},
		Uses:       []string{"pack logic"},
		ThirdParty: []string{"go.bytecodealliance.org/pkg"},
		Only: []Exception{
			{"hosts/packs/net", "net/http", "the net pack's requests, sent through wasihttp"},
			{"hosts/packs/wasihttp", "net/http", "an http.RoundTripper over wasi:http. The host opens the socket"},
		},
	},
	{
		Name: "hosts/registry", Layer: Edges, Page: "hosts",
		What:       "a server that hands packs out by digest",
		Dirs:       []string{"hosts/registry"},
		ThirdParty: []string{"github.com/opencontainers", "oras.land/oras-go"},
		Powers:     []string{"net/http"},
	},

	{
		Name: "programs", Layer: Programs, Page: "programs",
		What: "everything with a main, and what only those share",
		Dirs: []string{
			"apps/...", "cmd/...", "docs/learn/examples/...", "tools",
			"grpc/cmd/...", "handlers/temporal/cmd/...", "handlers/temporal/internal/...",
			"handlers/temporal/workers/...", "hosts/player/samples/...", "hosts/registry/cmd/...",
			"mcp/cmd/...", "paint/cmd/...", "serve/browser/sample", "clients/android/...",
		},
	},

	{
		Name: "arch", Layer: Foundations, Page: "building",
		What: "this map, and the tests that hold the code to it",
		Dirs: []string{"internal/arch"},
	},
}

// powers are the standard packages that reach outside the process, or into the
// JavaScript or C around it. A subpackage counts too, except in harmless.
var powers = []string{"net", "os/exec", "plugin", "syscall/js", "C"}

// harmless are packages below a power that only handle text.
var harmless = []string{"net/mail", "net/netip", "net/textproto", "net/url"}
