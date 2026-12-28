package arch

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Folder is a folder with a CLAUDE.md of its own, which leads from the code to
// its docs. A folder below it needs one only when another page describes it.
type Folder struct {
	Dir  string
	What string
	Page string // Page.Name
	// More are links besides those to the page, the map and the rules.
	More []Link
	// Rules are the parts of docs/architecture/rules.md that matter most here.
	Rules []string
	// Tests is how to run what the root's go test does not.
	Tests string
}

// Link is a file, from the root and with an anchor if need be, and when to
// read it.
type Link struct{ To, Text, When string }

const (
	propRules   = "properties-and-the-ui-goroutine"
	paintRules  = "layout-and-paint"
	inputRules  = "input"
	markupRules = "markup"
	jobRules    = "goroutines"
)

// ruleLinks are what a link to a part of the rules says.
var ruleLinks = map[string]Link{
	propRules:   {Text: "Properties and the UI goroutine", When: "before you read or set a property"},
	paintRules:  {Text: "Layout and paint", When: "before you change `Measure`, `Arrange` or `Render`"},
	inputRules:  {Text: "Input", When: "before you change where a key or the mouse goes"},
	markupRules: {Text: "Markup", When: "before you add an element or an attribute"},
	jobRules:    {Text: "Goroutines", When: "before you start a goroutine"},
}

const ownModule = "A module of its own. The root's `go test ./...` skips it: run it here."

// Folders are in the order of the root CLAUDE.md. The root folder is package
// gooey, and its CLAUDE.md is the root one.
var Folders = []Folder{
	{Dir: "prop", What: "the property graph", Page: "properties", Rules: []string{propRules}},
	{Dir: "render", What: "the cell buffer and the flusher", Page: "rendering"},
	{Dir: "graphics", What: "the encoders of the pixel protocols", Page: "rendering"},
	{Dir: "internal/clusterseam", What: "where one character ends and the next begins", Page: "rendering"},
	{Dir: "input", What: "from bytes to keys, mouse and paste", Page: "input", Rules: []string{inputRules},
		More: []Link{{"docs/learn/concepts/input-routing.md", "Input routing", "for which component gets an event"}}},
	{Dir: "term", What: "the terminal: raw mode, what it can do, reading it", Page: "input", Rules: []string{jobRules}},
	{Dir: "components", What: "the built-in components", Page: "components",
		Rules: []string{paintRules, propRules, jobRules},
		More: []Link{
			{"docs/architecture/composition.md", "Components, layout and the Composer", "for how any component is laid out and painted"},
			{"docs/learn/06-custom-components.md", "Write your own component", "before you add one"},
			{"docs/learn/concepts/overlays.md", "Overlays", "for what opens over a page"},
		}},
	{Dir: "markup", What: "the loader of `.gooey` pages", Page: "markup", Rules: []string{markupRules},
		More: []Link{
			{"docs/markup-reference.md", "The markup reference", "for every element and attribute. Change it with the code"},
			{"docs/architecture/handlers.md", "Handlers and packs", "for the two kinds of namespace"},
		}},
	{Dir: "handlers", What: "what a page can do beyond its app: fetch, read, run", Page: "handlers",
		Rules: []string{jobRules},
		More: []Link{
			{"docs/markup-reference.md#handler-namespaces", "The markup reference", "for each function. Change it with the code"},
			{"docs/learn/howto/howto-handlers.md", "How to use them", "for the reader's side"},
		},
		Tests: "`exec` and `temporal` are modules of their own. The root's `go test ./...` skips them: run it in each."},
	{Dir: "packs", What: "Temporal's own API as activities, one module for each part", Page: "handlers",
		Tests: "Each folder is a module of its own. The root's `go test ./...` skips them: run it in each."},
	{Dir: "control", What: "what an agent or a tool can do with a running app", Page: "control",
		Rules: []string{propRules},
		More:  []Link{{"docs/learn/08-remote-control.md", "Control an app from outside", "for the reader's side"}}},
	{Dir: "internal/viewport", What: "the hook that lets the control plane resize an app", Page: "control"},
	{Dir: "grpc", What: "the control plane and served pages, over gRPC", Page: "control", Rules: []string{propRules, jobRules},
		More:  []Link{{"docs/architecture/serving.md", "Served pages", "for `ServeServer`"}},
		Tests: ownModule},
	{Dir: "mcp", What: "the control plane, over MCP", Page: "control", Rules: []string{propRules, jobRules}, Tests: ownModule},
	{Dir: "proto", What: "the contracts of `gooey.control.v1` and `gooey.serve.v1`", Page: "control",
		More: []Link{
			{"docs/architecture/serving.md", "Served pages", "for the second of them"},
			{"clients/README.md", "The generated clients", "after each change here: it has the command that writes the code again"},
		}},
	{Dir: "clients", What: "the generated clients, and the page that draws a served one", Page: "serving",
		More: []Link{{"clients/README.md", "The clients", "for how each is made and published"}}},
	{Dir: "clients/android", What: "the Gooey app for Android: many servers, and files on the phone", Page: "serving",
		More: []Link{{"clients/android/README.md", "The app", "for its parts, how to build it, and what it trusts"}}},
	{Dir: "serve", What: "a page as a tree of roles, for a client that draws it", Page: "serving", Rules: []string{propRules},
		More: []Link{{"conformance/README.md", "The conformance cases", "when you change a role, a hint or an answer"}}},
	{Dir: "grpc/web", What: "a served page over HTTP", Page: "serving",
		More: []Link{{"clients/web/gooey-react/README.md", "gooey-react", "before you touch `page/`, which is built from it"}}},
	{Dir: "conformance", What: "the cases that every client and server of a served page must pass", Page: "serving",
		More: []Link{{"conformance/README.md", "The format of a case", "before you add one"}}},
	{Dir: "validate", What: "form rules as computeds", Page: "forms",
		More: []Link{{"docs/learn/howto/howto-forms.md", "Forms", "for the reader's side"}}},
	{Dir: "settings", What: "stored settings as properties", Page: "forms", Rules: []string{jobRules}},
	{Dir: "format", What: "values as text", Page: "forms",
		More: []Link{{"docs/learn/howto/howto-format.md", "Formatting", "for the reader's side"}}},
	{Dir: "imaging", What: "image files, by their content", Page: "imaging"},
	{Dir: "imagefmt", What: "image formats with heavy dependencies: SVG", Page: "imaging",
		Tests: "`svg` is a module of its own. The root's `go test ./...` skips it: run it there."},
	{Dir: "paint", What: "2D drawing, from Go and from markup", Page: "imaging", Tests: ownModule},
	{Dir: "host", What: "the calls into the program that runs gooey", Page: "hosts"},
	{Dir: "hosts", What: "WebAssembly: the player, the packs, and the program that runs both", Page: "hosts",
		More: []Link{
			{"docs/wasm.md", "WASM in gooey", "for packs, their contract and their grants"},
			{"hosts/README.md", "Running under a host", "to build and run it"},
			{"docs/ADR/001-wasm-core-and-rust-host.md", "ADR-001", "for why the host is in Rust"},
			{"CLAUDE.md#verify", "Verify", "for the commands. No `go test` at the root reaches the Rust code"},
		},
		Tests: "`player`, `packs` and `registry` are modules of their own. The root's `go test ./...` skips them: run it in each."},
	{Dir: "hosts/packs", What: "the packs built from this repository, and what they share", Page: "wasm",
		More:  []Link{{"docs/architecture/handlers.md", "Handlers and packs", "for the cores that a native pack shares with these"}},
		Tests: ownModule},
	{Dir: "apps", What: "the designer and the showcase apps", Page: "programs", Rules: []string{jobRules},
		Tests: "Each is a module of its own, but for `intro`. CI vets them and does not run their tests, so run `go test ./...` in the one you change."},
	{Dir: "cmd", What: "the demos in the root module", Page: "programs",
		More: []Link{{"docs/demos.md", "The demo catalog", "when you change what a demo shows or its keys"}}},
	{Dir: "leak", What: "the test helper that finds goroutines left running", Page: "building", Rules: []string{jobRules}},
	{Dir: "internal/arch", What: "the map, the rules and the docs' tables, and the tests that hold the code to them", Page: "building",
		More: []Link{{"docs/architecture/map.md#changing-it", "Changing the map", "before you loosen a rule"}}},
	{Dir: "tools", What: "the tools that the build uses, away from what people import", Page: "building", Tests: ownModule},
	{Dir: "docs", What: "the docs", Page: "building",
		More: []Link{
			{"docs/architecture.md", "The architecture", "for the page of each subsystem. Its tables are written by `go test ./internal/arch -update`"},
			{"docs/specs/README.md", "The design records", "before you add one: each has a line in `internal/arch/records.go`"},
		},
		Tests: "Tests in the root module read these files: names, line numbers, links and examples. Run `go test . ./internal/arch` there."},
}

func (f Folder) page() Page {
	p := pageNamed(f.Page)
	if p == nil {
		panic(f.Dir + " names no page")
	}
	return *p
}

// Guide is the text of f's CLAUDE.md.
func (f Folder) Guide(parts []Part) string {
	at := path.Join(f.Dir, "CLAUDE.md")
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->\n\n")
	fmt.Fprintf(&b, "# %s\n\n%s.\n\n", f.Dir, upperFirst(f.What))
	link := func(text, to, when string) {
		file, anchor, _ := strings.Cut(to, "#")
		to = from(at, file)
		if anchor != "" {
			to += "#" + anchor
		}
		fmt.Fprintf(&b, "- [%s](%s): %s.\n", text, to, when)
	}
	page := f.page()
	link(page.Title, page.File(), "how it works and why, before you change it")
	for _, m := range f.More {
		link(m.Text, m.To, m.When)
	}
	for _, r := range f.Rules {
		link("The rules: "+ruleLinks[r].Text, "docs/architecture/rules.md#"+r, ruleLinks[r].When)
	}
	mine := f.parts(parts)
	if len(mine) > 0 {
		link("The map", "docs/architecture/map.md", "before you add an import")
	}
	if len(mine) == 1 && mine[0].Layer != Programs {
		imports := list(mine[0].Uses, "")
		if out := list(mine[0].ThirdParty, "`"); out != "" {
			imports = strings.TrimPrefix(imports+", "+out, ", ")
		}
		if imports == "" {
			imports = "the standard library alone"
		}
		fmt.Fprintf(&b, "\nMay import: %s.\n", imports)
	}
	if f.Tests != "" {
		fmt.Fprintf(&b, "\n%s\n", f.Tests)
	}
	return b.String()
}

// parts are those with a folder in f.
func (f Folder) parts(parts []Part) []Part {
	return slices.DeleteFunc(slices.Clone(parts), func(p Part) bool {
		return !slices.ContainsFunc(p.Dirs, func(d string) bool {
			g := folderOf(strings.TrimSuffix(d, "/..."))
			return g != nil && g.Dir == f.Dir
		})
	})
}

// folderOf is the nearest folder of Folders at or above dir.
func folderOf(dir string) *Folder {
	for ; dir != "."; dir = path.Dir(dir) {
		for i := range Folders {
			if Folders[i].Dir == dir {
				return &Folders[i]
			}
		}
	}
	return nil
}

// folderTable is the list in the root CLAUDE.md.
func folderTable() string {
	var b strings.Builder
	b.WriteString("\n| Folder | Its page |\n|---|---|\n")
	root := pageNamed("composition")
	fmt.Fprintf(&b, "| the root package | [%s](%s) |\n", root.Title, root.File())
	for _, p := range Pages {
		var dirs []string
		for _, f := range Folders {
			if f.Page == p.Name {
				dirs = append(dirs, fmt.Sprintf("[`%s`](%s/CLAUDE.md)", f.Dir, f.Dir))
			}
		}
		if len(dirs) > 0 {
			fmt.Fprintf(&b, "| %s | [%s](%s) |\n", strings.Join(dirs, ", "), p.Title, p.File())
		}
	}
	b.WriteString("\n")
	return b.String()
}
