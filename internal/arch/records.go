package arch

import (
	"fmt"
	"regexp"
	"slices"
)

// Status is how much of a design record exists.
type Status string

const (
	Built    Status = "Built"
	Partly   Status = "Partly built"
	NotBuilt Status = "Not built"
	Kept     Status = "Kept"        // nothing to build: a way of working, or a measurement
	Declined Status = "Turned down" // the record's answer was no
)

// Record is one design record: a file in docs/specs, docs/plans or docs/ADR.
// The record itself keeps what was decided on its date. What became of it is
// said here, and only here.
type Record struct {
	File   string // from docs
	Status Status
	Page   string   // the page of docs/architecture that it belongs to
	Says   string   // the decision, in one line
	Left   string   // what is not built. Partly and NotBuilt have one
	Later  []string // later records that change a part of it
}

// Topic is a page of docs/architecture, or of docs for wasm.
type Topic struct{ Page, Title string }

// PageTitles are the pages, in reading order.
var PageTitles = []Topic{
	{"properties", "Properties"},
	{"rendering", "Rendering"},
	{"composition", "Components, layout and the Composer"},
	{"input", "Terminal and input"},
	{"runtime", "The runtime"},
	{"components", "The built-in components"},
	{"markup", "Markup"},
	{"handlers", "Handlers and packs"},
	{"control", "The control plane"},
	{"serving", "Served pages"},
	{"forms", "Forms, settings and formatting"},
	{"imaging", "Images and drawing"},
	{"wasm", "WebAssembly packs and hosts"},
	{"programs", "Apps and demos"},
	{"building", "How the repository is built"},
}

// Records are all of them, by file.
var Records = []Record{
	{File: "ADR/001-wasm-core-and-rust-host.md", Status: Partly, Page: "wasm",
		Says: "code from outside runs as WebAssembly, under a Rust host that keeps every rule",
		Left: "signatures, a policy for each call, sending a call elsewhere (#637)"},
	{File: "plans/2026-12-21-gooey-packs-wasm.md", Status: Built, Page: "wasm",
		Says: "the steps to the first packs, str and sets"},
	{File: "plans/2026-12-21-gooey-runner-m1.md", Status: Built, Page: "wasm",
		Says: "the steps to `gooey app.gooey`"},
	{File: "plans/2026-12-21-gooey-web-engine.md", Status: Built, Page: "wasm",
		Says: "the steps to a page in a desktop window"},
	{File: "plans/2026-12-22-gooey-pack-registry.md", Status: Built, Page: "wasm",
		Says: "the steps to packs from a registry"},

	{File: "specs/2026-08-10-activity-islands.md", Status: NotBuilt, Page: "handlers",
		Says: "panels served by Temporal activities, with no workflow and the state in the client", Left: "all of it (#107)"},
	{File: "specs/2026-08-10-adornments.md", Status: Built, Page: "components",
		Says:  "decoration of a component is a layer that anchors to it, and Tooltip is its first user",
		Later: []string{"specs/2026-08-30-overlay-layer.md", "specs/2026-09-05-overlay-ranks.md"}},
	{File: "specs/2026-08-10-bindable-visibility.md", Status: Built, Page: "composition",
		Says: "a bound Visibility gets an observer in the Composer, so layout still reads nothing"},
	{File: "specs/2026-08-10-browser-branches.md", Status: Built, Page: "programs",
		Says:  "the demo browser can open the demos of another branch or worktree",
		Later: []string{"specs/2026-08-30-overlay-layer.md"}},
	{File: "specs/2026-08-10-colorpicker-pixel.md", Status: Built, Page: "components",
		Says: "ColorPicker draws real gradients where the terminal has a pixel protocol"},
	{File: "specs/2026-08-10-companions.md", Status: Built, Page: "runtime",
		Says: "a service that the UI needs starts before it and ends after it"},
	{File: "specs/2026-08-10-container-backgrounds.md", Status: Built, Page: "composition",
		Says: "a container's background repaints what lies on it, in z-order"},
	{File: "specs/2026-08-10-datatemplates.md", Status: Built, Page: "components",
		Says: "ItemsView makes a component per visible row from a template, and keeps the ones that stay"},
	{File: "specs/2026-08-10-exec-pack.md", Status: Built, Page: "handlers",
		Says: "a page runs only commands that the host listed, and never through a shell"},
	{File: "specs/2026-08-10-format-constructors.md", Status: Built, Page: "forms",
		Says: "a formatter is a computed property, so formatted text repaints itself"},
	{File: "specs/2026-08-10-fs-pack.md", Status: Built, Page: "handlers",
		Says: "the root that the host gives is all that a page can read, and writing is a grant of its own"},
	{File: "specs/2026-08-10-grpc-contract.md", Status: Built, Page: "control",
		Says: "the contract comes first, and only grows. gRPC and MCP are two doors to one service"},
	{File: "specs/2026-08-10-image-formats.md", Status: Built, Page: "imaging",
		Says: "formats register by their first bytes, and SVG is a module of its own"},
	{File: "specs/2026-08-10-input-2.md", Status: Built, Page: "input",
		Says:  "capture, tunnelling and CanExecute are one design",
		Later: []string{"specs/2026-08-23-clipboard-and-bracketed-paste.md"}},
	{File: "specs/2026-08-10-markup-companions.md", Status: Built, Page: "markup",
		Says: "a page may declare a process that it needs, and a host can refuse that"},
	{File: "specs/2026-08-10-markup-declared-properties.md", Status: Built, Page: "markup",
		Says: "a property declared in markup is an ordinary one, with a type and a default"},
	{File: "specs/2026-08-10-mcp-server.md", Status: Built, Page: "control",
		Says: "an agent reads the tree, sends input and patches markup, over local HTTP, when the app opts in"},
	{File: "specs/2026-08-10-pack-distribution.md", Status: Built, Page: "handlers",
		Says: "importing gooey never brings an SDK, and registering a pack is the grant"},
	{File: "specs/2026-08-10-package-reorg.md", Status: Built, Page: "building",
		Says: "they are components and not widgets, and they live in a package that the core never imports"},
	{File: "specs/2026-08-10-pipeline-grammar-v2.md", Status: NotBuilt, Page: "handlers",
		Says: "errors, progress, several targets and retry, as stages after a handler's call", Left: "all of it (#38)"},
	{File: "specs/2026-08-10-popup.md", Status: Built, Page: "components",
		Says: "one primitive places, opens and dismisses what floats"},
	{File: "specs/2026-08-10-reader-design.md", Status: Built, Page: "programs",
		Says: "the feed reader, and the UserControl that it needed"},
	{File: "specs/2026-08-10-remote-handlers-design.md", Status: Built, Page: "handlers",
		Says:  "an xmlns names a provider, and an event can call it with no code in the app",
		Later: []string{"specs/2026-08-10-pipeline-grammar-v2.md"}},
	{File: "specs/2026-08-10-rendering-2.md", Status: Built, Page: "rendering",
		Says: "the flush sends the cells that differ, and the Composer owns each picture's place"},
	{File: "specs/2026-08-10-root-package-facade.md", Status: Declined, Page: "building",
		Says: "should the root package move behind aliases? No: accept it as it is"},
	{File: "specs/2026-08-10-runtime-signals.md", Status: Built, Page: "runtime",
		Says: "App owns the loop and the terminal, and a signal is an event of the loop"},
	{File: "specs/2026-08-10-styles-and-resources.md", Status: Partly, Page: "markup",
		Says: "resources belong to the subtree that declares them, and a style is a set of setters",
		Left: "selectors and the :focus and :hover states (#57), the demos' move to styles (#58)"},
	{File: "specs/2026-08-10-tabs.md", Status: Built, Page: "components",
		Says: "Tabs builds every page and shows one"},
	{File: "specs/2026-08-10-temporal-visibility-stdlib.md", Status: Built, Page: "handlers",
		Says: "an activity pack is a thin wrapper of Temporal's own messages, and knows nothing of gooey"},
	{File: "specs/2026-08-10-toolkit-wave1.md", Status: Built, Page: "components",
		Says: "the first six toolkit components, as built"},
	{File: "specs/2026-08-10-toolkit-wave2.md", Status: Built, Page: "components",
		Says:  "MenuBar and toasts, and how they take the keys and the pointer",
		Later: []string{"specs/2026-08-30-overlay-layer.md", "specs/2026-09-05-overlay-ranks.md"}},
	{File: "specs/2026-08-10-tty-read-lifecycle.md", Status: Built, Page: "input",
		Says: "never call Fd() on the terminal, or a waiting read cannot be ended"},
	{File: "specs/2026-08-10-validation-core.md", Status: Built, Page: "forms",
		Says: "a validator is a computed property, so the graph is what notifies"},
	{File: "specs/2026-08-10-workflow-driven-development.md", Status: Kept, Page: "building",
		Says: "new demos and components go through a scripted interview, build and review"},
	{File: "specs/2026-08-11-component-catalog-and-wysiwyg-builder.md", Status: Built, Page: "markup",
		Says: "the element table is the catalog, an unknown attribute is an error, and the designer reads the same table"},
	{File: "specs/2026-08-11-design-surface.md", Status: Partly, Page: "programs",
		Says:  "the designer shows a live page that does not act, and edits it by pointing",
		Left:  "what is open is in its own list",
		Later: []string{"specs/2026-08-15-designer-selection-and-drag.md", "specs/2026-08-14-frozen-observed.md"}},
	{File: "specs/2026-08-11-type-ahead-search.md", Status: Built, Page: "components",
		Says: "typing in a list moves to the first match. It is a behavior that a page attaches"},
	{File: "specs/2026-08-12-settings-store.md", Status: Built, Page: "forms",
		Says: "a setting is an ordinary property, and the host owns where it is kept"},
	{File: "specs/2026-08-12-value-namespaces.md", Status: Built, Page: "handlers",
		Says: "a function in a binding is a computed property, and reading is a grant of its own"},
	{File: "specs/2026-08-14-frozen-observed.md", Status: Built, Page: "composition",
		Says:  "the Composer watches Frozen, so a subtree stops acting in the frame that freezes it",
		Later: []string{"specs/2026-08-23-frozen-allow-sets.md"}},
	{File: "specs/2026-08-14-island-grants.md", Status: Built, Page: "control",
		Says: "a server carries a grant, and a guest reaches one subtree and one set of names"},
	{File: "specs/2026-08-15-apps-rename.md", Status: Built, Page: "building",
		Says: "showcase programs live in apps, and this is where an old path is looked up"},
	{File: "specs/2026-08-15-designer-selection-and-drag.md", Status: Built, Page: "programs",
		Says: "what a click selects is worked out from the tree, and a grid is asked where its cells are"},
	{File: "specs/2026-08-15-third-party-binding-surface.md", Status: Built, Page: "markup",
		Says: "an app's own component binds with the same helpers as a built-in one"},
	{File: "specs/2026-08-23-clipboard-and-bracketed-paste.md", Status: Built, Page: "input",
		Says: "a paste is one event, and the clipboard is only written"},
	{File: "specs/2026-08-23-control-plane-connection-state.md", Status: Built, Page: "control",
		Says: "a server reports its sessions or its end. A stateless one has no clients to count"},
	{File: "specs/2026-08-23-element-icons.md", Status: Built, Page: "markup",
		Says: "an element names its icon, and who draws it brings the picture"},
	{File: "specs/2026-08-23-filewatcher.md", Status: Built, Page: "components",
		Says: "what counts as a change of a file is decided once"},
	{File: "specs/2026-08-23-free-adornments.md", Status: Built, Page: "components",
		Says: "an adornment may follow the pointer in place of a component"},
	{File: "specs/2026-08-23-frozen-allow-sets.md", Status: Built, Page: "composition",
		Says:  "Frozen answers with a set of what still acts",
		Later: []string{"specs/2026-09-05-frozen-allow-error.md"}},
	{File: "specs/2026-08-23-layout-cycle-bounds.md", Status: Built, Page: "composition",
		Says: "a tree that contains itself costs one frame and a report, never the process"},
	{File: "specs/2026-08-23-layout-grants.md", Status: Built, Page: "markup",
		Says: "a container declares the placement attributes that it gives its children"},
	{File: "specs/2026-08-23-scrolling.md", Status: Built, Page: "components",
		Says: "the scroll arithmetic is shared, and each pane owns its window"},
	{File: "specs/2026-08-25-clipping.md", Status: Built, Page: "rendering",
		Says: "a component cannot paint outside its own rectangle"},
	{File: "specs/2026-08-27-display-width.md", Status: Built, Page: "rendering",
		Says:  "a column of the buffer is a column of the terminal",
		Later: []string{"specs/2026-12-24-cluster-windowing.md"}},
	{File: "specs/2026-08-30-overlay-layer.md", Status: Built, Page: "composition",
		Says:  "what floats paints in a layer above the page, wherever it is declared",
		Later: []string{"specs/2026-09-05-overlay-ranks.md", "specs/2026-09-09-ranked-hit-testing.md"}},
	{File: "specs/2026-09-01-paste-marker-grace.md", Status: Built, Page: "input",
		Says: "typed keys that look like the start of a paste wait for a moment, and no longer"},
	{File: "specs/2026-09-05-frozen-allow-error.md", Status: Built, Page: "components",
		Says: "a bound Allow that cannot be read allows nothing, and can report why"},
	{File: "specs/2026-09-05-menu-item-icons.md", Status: Built, Page: "components",
		Says: "a menu item has a picture where the terminal draws one, and a character elsewhere"},
	{File: "specs/2026-09-05-one-shot-overlay-order.md", Status: Built, Page: "composition",
		Says: "both ways to paint ask one function what is on top"},
	{File: "specs/2026-09-05-overlay-ranks.md", Status: Built, Page: "composition",
		Says:  "popups, then toasts, then adornments, by rank",
		Later: []string{"specs/2026-09-09-ranked-hit-testing.md"}},
	{File: "specs/2026-09-05-pseudo-elements.md", Status: Built, Page: "markup",
		Says: "an element that only its parent reads is declared, and refuses what it would ignore"},
	{File: "specs/2026-09-05-zorder-doc-sweep.md", Status: Built, Page: "building",
		Says: "a rule that changed is swept from every text, and a test keeps it out"},
	{File: "specs/2026-09-09-alpha-less-encoders.md", Status: Built, Page: "rendering",
		Says: "an encoder says that it has no transparency, and the drawing is then another one"},
	{File: "specs/2026-09-09-ranked-hit-testing.md", Status: Built, Page: "input",
		Says: "the click finds what paints last"},
	{File: "specs/2026-12-19-role-set-v1.md", Status: Built, Page: "serving",
		Says:  "a served page uses a fixed set of roles, and markup that needs more is refused",
		Later: []string{"specs/2026-12-24-role-set-v2.md"}},
	{File: "specs/2026-12-19-serve-contract.md", Status: Built, Page: "serving",
		Says: "the client opens a page by its id and sends acts. It never sends markup or values"},
	{File: "specs/2026-12-21-actionable-toasts.md", Status: Built, Page: "components",
		Says: "a toast can be a small piece of markup with its own commands"},
	{File: "specs/2026-12-21-gooey-packs-wasm.md", Status: Built, Page: "wasm",
		Says:  "the contract between a page, its packs and the host",
		Later: []string{"specs/2026-12-24-gooey-pack-grants.md"}},
	{File: "specs/2026-12-21-gooey-runner-design.md", Status: Partly, Page: "wasm",
		Says:  "one program opens a .gooey file and runs it",
		Left:  "a page served to a client far away, and the .NET MAUI window",
		Later: []string{"specs/2026-12-21-gooey-web-engine.md"}},
	{File: "specs/2026-12-21-gooey-web-engine.md", Status: Built, Page: "wasm",
		Says: "the same page in a desktop window, and the picker between the two"},
	{File: "specs/2026-12-21-packages-and-wasm-functions.md", Status: Partly, Page: "wasm",
		Says:  "the document is the app, and it names the packs that it needs",
		Left:  "discovery, signatures, and calls to other places (#637)",
		Later: []string{"specs/2026-12-21-gooey-packs-wasm.md", "specs/2026-12-24-gooey-pack-grants.md"}},
	{File: "specs/2026-12-22-gooey-pack-registry.md", Status: Built, Page: "wasm",
		Says: "a page can name a pack on a server, and its digest is what vouches for it"},
	{File: "specs/2026-12-24-cluster-windowing.md", Status: Built, Page: "rendering",
		Says: "cutting text between whole characters is one place's job"},
	{File: "specs/2026-12-24-functions-runtime.md", Status: Partly, Page: "wasm",
		Says: "a function starts on a request and stays warm",
		Left: "all but the first step, which runs on one machine (#785)"},
	{File: "specs/2026-12-24-gooey-pack-grants.md", Status: Built, Page: "wasm",
		Says: "a pack reaches nothing until the person who starts the host allows it"},
	{File: "specs/2026-12-24-pack-sizes.md", Status: Kept, Page: "wasm",
		Says: "what fills a pack, measured. Nothing was changed for it"},
	{File: "specs/2026-12-24-role-set-v2.md", Status: Built, Page: "serving",
		Says: "a node also says how the thing that it shows is doing"},
	{File: "specs/2026-12-24-serve-web-client.md", Status: Built, Page: "serving",
		Says: "a browser draws the page with its own controls, over plain HTTP"},
	{File: "specs/2026-12-25-serve-in-the-page.md", Status: Built, Page: "serving",
		Says: "the same page with the engine inside the browser"},
}

// recordName is how a record's file is called: with its date, or for an ADR
// with its number.
var recordName = regexp.MustCompile(`^(?:ADR/(\d{3})|(?:specs|plans)/(\d{4}-\d{2}-\d{2}))-.`)

// recordProblems compares the table with the files, given from docs.
func recordProblems(records []Record, files []string) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	known := map[string]bool{}
	for _, r := range records {
		if known[r.File] {
			add("Records names %s twice", r.File)
		}
		known[r.File] = true
	}
	for _, f := range files {
		if !known[f] {
			add("docs/%s has no line in Records (internal/arch/records.go). Say there what became of it", f)
		}
	}
	statuses := []Status{Built, Partly, NotBuilt, Kept, Declined}
	for _, r := range records {
		if !slices.Contains(files, r.File) {
			add("Records names docs/%s, and there is no such file", r.File)
		}
		if !recordName.MatchString(r.File) {
			add("%s has a name that does not start with its date, or with a number when it is an ADR", r.File)
		}
		if !slices.Contains(statuses, r.Status) {
			add("%s has %q, no Status that this package has", r.File, r.Status)
		}
		if !slices.ContainsFunc(PageTitles, func(t Topic) bool { return t.Page == r.Page }) {
			add("%s belongs to %q, and there is no page called %s", r.File, r.Page, r.Page)
		}
		if r.Says == "" {
			add("%s needs a Says", r.File)
		}
		if open := r.Status == Partly || r.Status == NotBuilt; open && r.Left == "" {
			add("%s is not all built, and does not say in Left what is missing", r.File)
		} else if !open && r.Left != "" {
			add("%s is built, and has a Left", r.File)
		}
		for _, l := range r.Later {
			if !known[l] {
				add("%s is changed by %s, and that is no record", r.File, l)
			}
		}
	}
	return out
}
