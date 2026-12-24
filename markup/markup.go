// Package markup is the POC of gooey's XAML-analog authoring surface:
// XML elements map to components, attributes to properties, and {{...}}
// expressions (Go-template syntax) to bindings resolved against a
// property registry — no reflection.
//
// A control file may also DECLARE its property surface with
// <x:Property> (see property.go): declared markup properties are
// ordinary dependency properties, registered from markup rather than
// from Go — one property system throughout.
//
// POC scope: builtin builders for Border/Grid/VStack/HStack/Text/Button,
// custom component registration, `{{.Path}}` bindings in text content
// (resolved to typed property handles — see textBindableTypes for the
// scalars a label can render — becoming computed strings), event
// bindings resolved to gooey.Commands (Click,
// <KeyBinding Command=…>), named elements (Name="...") collected for
// code-behind lookup, and a polling file watcher for hot reload.
package markup

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/imaging"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// Element is a parsed markup node.
type Element struct {
	Name string
	// Space is the element name's resolved namespace URI. It is empty
	// for a document with no default xmlns, the default URI for ordinary
	// elements, and the language-services URI for <x:Property> — which
	// is how declarations are told apart from components without
	// reserving any element name.
	Space    string
	Attrs    map[string]string
	Children []Element
	Text     string
	// Props holds this element's PROPERTY ELEMENTS, keyed by the part
	// after the dot: <ItemsView.ItemTemplate> lands under "ItemTemplate"
	// on the ItemsView. They are structured attributes — an attribute
	// whose value is markup rather than a string — so they are handed to
	// the parent's builder and never built as tree children.
	//
	// This is XAML's property-element syntax, and it is the general
	// mechanism, not an ItemTemplate special case: <x:Property> lands
	// here next.
	Props map[string]Element

	// parent is the enclosing element's name, stamped during parsing.
	// It exists for attached-property validation: Grid.Row is only
	// meaningful on a child of a <Grid>, so the check needs to know what
	// the child is actually inside. Unexported because it is derived
	// from the document rather than written in it — a caller
	// constructing an Element by hand has no parent to declare.
	parent string
}

// Builder constructs a component from an element. Custom components receive
// the raw element and can interpret attributes however they like.
type Builder func(e Element, ctx *Context) (gooey.Component, error)

// Context is the binding environment a markup file is built against.
type Context struct {
	// Values resolves {{.Name}} roots. In text position a leaf may be a
	// *prop.Property[T] (bound) or a plain T (static) for any T in
	// textBindableTypes, not string alone; attributes that REQUIRE a
	// binding are narrower and say so at their own call sites.
	Values map[string]any
	// catalogNoIncludes memoizes catalog(false) for the duration of one
	// document.build, which clears and restores it. Not a cache across
	// builds: Context.Elements is the host's to change between them.
	catalogNoIncludes *[]ElementSpec
	// Styles resolves Style="name" attributes.
	Styles map[string]render.Style
	// Components adds custom element builders (e.g. LogPane).
	//
	// A Builder is a FUNC, so an element registered here contributes a
	// name and nothing else: Catalog gives it AttrsKnown false, and
	// checkAttrs declines to validate anything on it. Prefer Elements
	// below when the component has an attribute vocabulary worth
	// declaring; this map remains correct for genuinely dynamic builders
	// and for the many hosts that were written before Elements existed.
	Components map[string]Builder
	// Elements adds custom elements WITH A DECLARATION — the same
	// *ElementDef the built-in vocabulary is made of, so a host's own
	// component is describable rather than merely nameable.
	//
	// The gap this closes is not cosmetic. The first consumer of the
	// catalog was the wysiwyg palette, which seeds an inserted element's
	// REQUIRED attributes (AttrSpec.Required + GoType) so that clicking a
	// palette entry produces markup that loads. A component registered
	// through Components has no Attrs for it to read, so the palette
	// emitted <ActivityBar Name="ActivityBar1"/> — and ActivityBar
	// requires a bound Sel=, so the insert failed to load with an error
	// naming an attribute the user was never offered a way to supply.
	//
	// Declaring also buys the check, and that is the larger half: with a
	// schema in hand, checkAttrs stops declining (attrcheck.go) and an
	// unknown attribute on a registered element becomes a load error with
	// a near-miss suggestion, exactly as on a built-in. Registering
	// through Components means a typo is silently ignored forever.
	//
	// Resolution order is Elements, then Components, then the built-in
	// registry, then the Includes convention. A name in BOTH maps is a
	// load error rather than a silent winner: which one won would
	// otherwise depend on nothing a reader can see.
	Elements map[string]*ElementDef
	// Handlers is the code-behind side of the event-binding split:
	// Click="OnSave" resolves here, while Click="{{.Save}}" resolves a
	// func in Values. The binding form works in markup-only controls;
	// the bare-name form needs a registry, so it needs code-behind.
	Handlers map[string]gooey.Action
	// Rules extends the <Validate> vocabulary: an attribute that is not
	// a built-in rule resolves here, the constructor receives the
	// attribute's literal and may reject it at load. Registration is the
	// grant, like Components and Handlers — rule bodies stay code, pages
	// keep the whole validation story in markup. An app that registers
	//
	//	ctx.Rules = map[string]markup.RuleFunc{
	//	    "Email": func(string) (validate.Rule[string], error) {
	//	        return validate.Pattern(`^[^@\s]+@[^@\s]+$`, "not an email"), nil
	//	    },
	//	}
	//
	// writes <Validate Email="true"/>. Built-in names win over
	// registered ones.
	Rules map[string]RuleFunc
	// Providers grants handler namespaces to this context alone. A
	// namespace URI is looked up here first, then in the process-global
	// RegisterHandlers registry, so a host that serves many documents
	// in one process can give each its own capabilities without the
	// grant leaking to the others. A control loaded from this context
	// inherits it.
	Providers map[string]HandlerProvider
	// Sealed stops this context reaching the process-global registries:
	// a handler namespace resolves from Providers only, and no value
	// namespace resolves at all. A host serving markup it did not write
	// seals the context, so a namespace registered for its own pages
	// with RegisterHandlers or RegisterValues is not granted to that
	// markup. A control or template row built from a sealed context is
	// sealed too.
	Sealed bool
	// Named collects Name="..." components during build — the
	// code-behind lookup surface (Find[T] reads from this).
	Named map[string]gooey.Component
	// Declared collects the resolved <x:Property> surface of every
	// control instance built through this context, keyed by the
	// instance's root component. Unlike Named — which is deliberately
	// scoped per instance — this registry is PAGE-WIDE: child contexts
	// inherit the same map, so nested control instances are visible from
	// the context the page was built against. That is what lets an
	// inspection surface (the MCP tree snapshot) report a control's
	// declared properties without reflection: the declarations are the
	// only property schema a markup-built component has.
	//
	// PAGE-WIDE STOPS AT AN ITEM-TEMPLATE ROW, and that is a narrowing
	// of the sentence above rather than an oversight. A row context is
	// built per realization and never unregisters, and nothing sweeps
	// retired rows — so sharing this map with rows meant a scrolling list
	// over a declaring template added one permanent entry, and kept one
	// dead row subtree reachable, per row ever shown. markup/itemsview.go
	// therefore leaves it unset and control() gives each row its own.
	//
	// The cost is real and belongs here rather than only in a test table:
	// a control instantiated inside an <ItemsView.ItemTemplate> is not in
	// the page registry, so control/snapshot.go finds no declared surface
	// for it and the MCP tree snapshot reports none. Page-wide visibility
	// of a row's declared surface is a goal worth having; it cannot be
	// bought with unbounded retention, and what it needs first is a
	// retirement seam, which is issue #512. This is the one full
	// statement of that gap: the two other sites that used to restate it
	// (markup/itemsview.go's Declared bullet and the rowPartition row in
	// markup/boundaryfields_test.go) now point here and cite the issue,
	// so closing it retires the note rather than leaving three copies to
	// find. Raised in review of #490.
	//
	// Created on demand at the first control instantiation; nil until
	// then. Rebuilding a page should reset it the way Named is reset —
	// Page.Build and Watch do — or stale instances accumulate.
	Declared map[gooey.Component]DeclaredSurface
	// Includes, when set, resolves unknown elements by convention: an
	// element <Card/> with no registered builder loads card.gooey from
	// this FS as a markup-only control (see Include). Zero
	// registration, zero code-behind.
	Includes fs.FS
	// Dispatcher marshals handler results onto the UI goroutine. It is
	// required by documents that use handler namespaces
	// ({{net:Get …}}) and unused by everything else.
	Dispatcher *gooey.Dispatcher
	// Dir is the OS directory the PAGE's HOST-SIDE paths resolve
	// against: a <Companion>'s working directory and its log file.
	//
	// A control INHERITS IT WHEN IT LEAVES IT EMPTY, which is the same
	// rule every other inheriting field follows. A setup returning a
	// Context with its own Dir keeps that one. This said "the page's, at
	// every depth", which reads as unconditional and is the one thing it
	// is not; corrected in review of #490, which is also where the
	// preceding "this document's" was corrected for leaving WHICH
	// document ambiguous exactly where the answer stops being obvious.
	//
	// EMPTY, NOT NIL. The condition the loader tests is `child.Dir == ""`
	// (usercontrol.go) and Dir is a string — it is never nil. Three doc
	// sites and a guard said "nil" in chorus, and the guard REQUIRED the
	// word, so an author correcting the wording to the accurate one
	// turned a test red for being right. Raised in review of #490.
	//
	// fsys is replaced while Dir is inherited, so for
	// UserControl(otherFS, …) the two deliberately disagree: markup
	// comes from the control's FS, host-side paths stay anchored to the
	// app's directory. Inheriting is what this branch changed it to,
	// from the process working directory it fell back to before. Set it
	// to the same directory the page's fs.FS was rooted at —
	//
	//	app = gooey.NewApp(markup.Page(os.DirFS(dir), "page.gooey", ctx))
	//	ctx.Dir = dir
	//
	// — because fs.FS cannot answer the question: os.DirFS(dir) offers no
	// way back to dir, and a child process needs a real path (chdir and
	// open do not take an fs.FS). Document-relative is the right default
	// for a configuration file, the way <Image Src=…> resolves against the
	// FS the document came from.
	//
	// Empty means the process's working directory, which is what a tree
	// built from bytes gets.
	Dir string

	// Variant specializes every document load on the terminal's pixel
	// protocol: with Variant "sixel", "page.gooey" resolves to
	// "page.sixel.gooey" when that file exists and to "page.gooey" when it
	// does not. See VariantOf for why this axis is a FILE rather than a
	// branch inside a component.
	//
	// Set it from the resolved encoder — App.Graphics().Name(), or "cells"
	// where there is none — AFTER capability detection, since before the
	// probe the honest answer is "unknown" and the base document is right.
	//
	// Empty disables the lookup entirely, which is what every existing app
	// gets: one document, loaded by the name it was asked for.
	Variant string

	// LoadedPackages is each WASM package the host loaded this run, keyed
	// by Id, as its first load declared it
	// (docs/specs/2026-12-21-gooey-packs-wasm.md §6.1). The page's build
	// (Build, Load) requires every wasm <Package> entry here with the same
	// Source and Digest; a control's build does not read it.
	LoadedPackages map[string]PackageDecl

	// fsys is the file system the current document was LOADED from,
	// installed by Load (and by control instantiation) for the duration
	// of the build — the same document-scoped save/restore the xmlns
	// table uses. It is what a literal <Image Src="logo.png"> resolves
	// against: assets ship beside the markup that names them, in
	// whichever FS that markup came from. A tree built from bytes
	// (markup.Build) has none, and falls back to Includes.
	fsys fs.FS
	// arms is the <Frozen AllowError> bookkeeping for the build in
	// flight. The four members travel together across every scope
	// boundary in this package, so they are ONE FIELD; see armScope for
	// what each is and for the review history that is the argument for
	// grouping them.
	arms armScope
	// ns is the document's xmlns prefix → URI table, captured by Build.
	// It is per-document, not per-app: a UserControl's markup declares
	// its own namespaces, so an included file cannot borrow a prefix
	// the page happened to declare.
	ns map[string]string
	// declared is the dependency properties of the control currently
	// being instantiated, installed for the duration of a setup call.
	// See Context.DeclaredProperties.
	declared map[string]any
	// res is the document's resource environment: the innermost
	// <X.Resources> scope of the element currently being built, plus the
	// document scope (resources.go). The zero value means "no
	// markup-declared resources", and every lookup then falls through to
	// Styles — which is why every existing document loads unchanged.
	res resourceEnv
	// controls is the chain of markup controls currently being
	// instantiated, outermost first — the ANCESTRY of the element being
	// built, not a set of everything seen. A control appearing twice in
	// it is a cycle (control.go), and a cycle here is a stack overflow at
	// LOAD time, before layout ever runs.
	//
	// It lives on the Context rather than in a package variable because
	// markup.Load is not confined to the UI goroutine — a file watcher
	// can load a document on its own goroutine — so shared mutable state
	// here would be a data race, and two concurrent loads would see each
	// other's ancestry.
	//
	// Ancestry, not history, is what makes sibling reuse legal: two
	// <Card/> elements side by side each extend their own copy, so
	// neither sees the other.
	//
	// A ROW SEAM RESETS IT, and rowDepth below is what replaces it
	// there. See MaxTemplateDepth.
	controls []string
	// rowDepth is how many <ItemsView.ItemTemplate> seams the build
	// currently being performed has crossed. It is what bounds a
	// recursive template, because `controls` cannot: see
	// MaxTemplateDepth.
	rowDepth int
	// wrapCommand, when set, wraps every command InvokeCommand resolves.
	// A <ToastHost.ToastTemplate> instance sets it to its toast's
	// wrapper, so that INVOKING an element inside a toast — a click, a
	// key binding, a menu item, a list's Activate — dismisses that toast
	// after its command runs, whether the command is bound to the
	// toast's values, names a code-behind handler or calls a handler
	// namespace. Change notifications and timer ticks go through Command
	// and are not wrapped. Nil everywhere else. It reaches everything built inside the toast,
	// rows and controls included, because a command inside them is
	// still inside the toast.
	wrapCommand func(gooey.Action) gooey.Action
}

// MaxTemplateDepth is how many <ItemsView.ItemTemplate> seams one load
// may descend through before the loader refuses.
//
// A ROW IS A LEGITIMATE RE-ENTRY, which is what distinguishes this from
// the control cycle check (usercontrol.go). `<Card/>` inside card.gooey
// never terminates: the ancestry alone proves it, because nothing about
// the data can stop it. A template that instantiates its own control is
// the tree-view shape — node.gooey showing a label and an <ItemsView>
// over the node's children, each child rendered by <Node/> — and it
// terminates for every source that is not self-supplying, because
// ItemsView.Validate realizes a probe row only for a NON-EMPTY
// collection. Identity cannot tell the two apart; it refuses both.
//
// It refused both for one round of #490, which is how this constant
// came to exist: inheriting the ancestry across the row seam fixed a
// self-supplying source that overflowed the stack at load, and turned
// a finite two-level tree into
//
//	markup: <ItemsView.ItemTemplate>: markup: control node.gooey
//	includes itself: node.gooey → node.gooey
//
// with the message's final clause — "instantiating it never
// terminates" — false at this seam. Raised in review of #490.
//
// SO THE ROW SEAM COUNTS INSTEAD, the way MeasureChild and ArrangeChild
// bound ChildComponents against gooey.MaxLayoutDepth rather than trying
// to recognise a cycle. A self-supplying source still fails at LOAD,
// with a message naming the template, rather than killing the process
// with `fatal error: stack overflow` — which skips Screen.Restore and
// leaves the terminal in raw mode.
//
// 64 because each level is a whole control instantiation whose probe
// row descends one more: a data-driven tree this deep along its first
// item is a data fault, and the deepest this repo has ever loaded is 2.
// It is not gooey.MaxLayoutDepth (512) because these are different
// quantities — that one bounds a visual tree walked per frame, this one
// bounds nested document loads — and reusing the number would make a
// change to either look safe for both.
const MaxTemplateDepth = 64

// document is one parsed markup file: its namespace table, the
// dependency properties its root declares, and the single visual child
// that is the control's content. Parsing is separated from building
// because an instantiation site needs the DECLARATIONS before it can
// resolve the attributes that build the context the content is built
// against.
type document struct {
	ns       map[string]string
	decls    declarations
	content  Element
	settings PageSettings
	res      *resourceBlock // <Gooey.Resources>; nil when the document declares none
	// pkgs is the root's <Gooey.Packages> slot as parsed, the zero
	// Element when there is none. It is read, not checked, here: a page
	// reads it (packages.go), and a control or include refuses it
	// (usercontrol.go).
	pkgs Element
}

// PageSettings are the declarations that belong to the DOCUMENT rather
// than to any element in it — attributes on <Gooey> itself. They are
// separated from everything else in this package because the host needs
// them BEFORE it builds a tree: an App is constructed with its options
// and only then asked for content, so a knob that changes construction
// cannot be discovered from the built component.
//
// Read them with ReadPageSettings, which parses without building.
type PageSettings struct {
	// Graphics forces the image protocol: kitty, sixel, iterm2 or
	// halfblock. Empty — the default — lets the terminal's capabilities
	// decide, which is right for an app that ships to unknown terminals.
	//
	// It lives in the document because it is a property of the ARTWORK a
	// page carries, not of the machine it runs on: a page built around a
	// detailed SVG wants real pixels wherever it runs, and detection
	// answers for whoever launched the process — which is the wrong
	// terminal whenever the app was started from a script, a recording
	// pty, or a supervisor.
	Graphics string

	// Render is how a window draws the page: RenderCells, the cells a
	// terminal would show, or RenderDesktop, with the page's controls and
	// text as a desktop's at the places those cells have. Empty means
	// RenderCells. A terminal has one way to draw and ignores it.
	Render string
}

// gooeyAttrs are the attributes <Gooey> itself accepts. Anything else on
// the root is a load error rather than a silent no-op, for the same
// reason it is on every other element: an attribute that does nothing
// looks exactly like one that works.
var gooeyAttrs = map[string]bool{"Graphics": true, "Render": true}

// graphicsModes is the closed set Graphics accepts. Keep it in step with
// the encoders a host can install; an unknown value fails at load rather
// than falling back, because falling back silently is how a page ends up
// rendering as blocks with no explanation.
var graphicsModes = map[string]bool{
	"kitty": true, "sixel": true, "iterm2": true, "halfblock": true,
}

// The values of PageSettings.Render.
const (
	RenderCells   = "cells"
	RenderDesktop = "desktop"
)

var renderModes = map[string]bool{RenderCells: true, RenderDesktop: true}

// ReadPageSettings parses a document far enough to read its <Gooey>
// attributes and no further. It builds nothing, binds nothing, and needs
// no Context — so a host can consult it while assembling the options it
// will construct the App with.
func ReadPageSettings(fsys fs.FS, name string) (PageSettings, error) {
	doc, err := loadDocument(fsys, name)
	if err != nil {
		return PageSettings{}, err
	}
	return doc.settings, nil
}

func parseDocument(src []byte) (*document, error) {
	root, ns, err := parse(src)
	if err != nil {
		return nil, err
	}
	if root.Name != "Gooey" {
		return nil, fmt.Errorf("markup: root element must be <Gooey>, got <%s>", root.Name)
	}
	settings, err := readGooeyAttrs(root.Attrs)
	if err != nil {
		return nil, err
	}
	res, err := rootResources(root)
	if err != nil {
		return nil, err
	}
	decls, kids, err := splitDeclarations(root)
	if err != nil {
		return nil, err
	}
	if len(kids) != 1 {
		return nil, fmt.Errorf("markup: <Gooey> must have exactly one child")
	}
	return &document{ns: ns, decls: decls, content: kids[0], settings: settings, res: res, pkgs: root.Props["Packages"]}, nil
}

// readGooeyAttrs validates the root's own attributes. xmlns declarations
// are consumed by the parser before this sees them, so anything left is
// either a document setting or a mistake.
func readGooeyAttrs(attrs map[string]string) (PageSettings, error) {
	var s PageSettings
	for k, v := range attrs {
		if !gooeyAttrs[k] {
			return s, fmt.Errorf("markup: <Gooey> has no attribute %q; it takes %s", k, quotedKeys(gooeyAttrs))
		}
		switch k {
		case "Graphics":
			if !graphicsModes[v] {
				return s, fmt.Errorf("markup: <Gooey Graphics=%q>: unknown mode; want %s", v, quotedKeys(graphicsModes))
			}
			s.Graphics = v
		case "Render":
			if !renderModes[v] {
				return s, fmt.Errorf("markup: <Gooey Render=%q>: unknown mode; want %s", v, quotedKeys(renderModes))
			}
			s.Render = v
		}
	}
	return s, nil
}

func quotedKeys(m map[string]bool) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, strconv.Quote(k))
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// Variant is the per-protocol suffix a document may specialize on:
// "kitty", "sixel", "iterm2", or "cells" where there is no pixel plane.
//
// It is Xamarin's platform-specific XAML, applied to the axis that
// actually varies in a terminal. A component's own tier check is binary —
// pixels or cells, `f.Graphics == nil || f.CellW <= 0 || f.CellH <= 0` —
// and that is the right shape for a component, because what changes
// between protocols is not what the component IS. It is what the terminal
// can be asked for, and that is where the protocols actually differ:
//
//   - sixel has NO ALPHA and 256 registers, so a translucent shadow is
//     simply not expressible; a transparent pixel is one with no register;
//   - kitty has real alpha AND image identity (graphics.IDEncoder), so a
//     placement can be moved or deleted without resending pixels;
//   - cells has neither, and every pixel component falls back to runes.
//
// All three conditions in that check are load-bearing: an encoder scales
// to cols*CellW × rows*CellH, so a protocol pinned without capabilities
// behind it asks for an image of zero pixels — and taking the pixel
// branch is what stops halfblock from painting the cells underneath, so
// the failure is a blank rectangle with no error anywhere.
//
// This paragraph used to end by NAMING the components that follow the
// rule, and the census went stale twice in two directions (#260): first
// listing image.go as compliant while image.go asked only the first
// condition (#251), then correcting the conditions while keeping the
// list, which promptly missed paint/shapes (#258). It was wrong a third
// way nobody caught, because a list invites you to check membership
// rather than content: two of the four files it named do not write that
// expression at all, they write its De Morgan dual, and a third reaches
// the cell size through locals. Derive it instead —
//
//	git grep -n -e 'Graphics == nil' -e 'Graphics != nil' -- '*.go'
//
// — and read what you get rather than counting it. Not every hit is a
// tier decision: Composer.placementOps asks Graphics alone and is right
// to, because it decides whether placements exist at all rather than
// which tier to paint. That exception is why this is a grep for a reader
// and not an assertion in a test.
//
// A layout that wants to spend those differently — a denser grid where
// chrome is cheap, a plainer one where it is not — says so in a FILE
// rather than in a branch inside a component. That keeps the difference
// where a designer can see it, which is the whole argument for markup.
//
// Empty means no specialization: every document resolves to its base name.
func VariantOf(protocol string) string { return protocol }

// resolveVariant picks the most specific file that exists:
// "page.kitty.gooey" before "page.gooey". A missing variant is not an
// error — it is the ordinary case, and falling back is the point.
//
// The suffix goes before the extension rather than after so the files sort
// together and keep their .gooey type: page.gooey, page.kitty.gooey.
func resolveVariant(fsys fs.FS, name, variant string) string {
	if variant == "" {
		return name
	}
	v := variantName(name, variant)
	if v == name {
		return name
	}
	if _, err := fs.Stat(fsys, v); err != nil {
		return name
	}
	return v
}

// variantName inserts the variant before the final extension.
func variantName(name, variant string) string {
	if variant == "" {
		return name
	}
	ext := path.Ext(name)
	if ext == "" {
		return name + "." + variant
	}
	return strings.TrimSuffix(name, ext) + "." + variant + ext
}

func loadDocument(fsys fs.FS, name string) (*document, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	doc, err := parseDocument(src)
	if err != nil {
		return nil, &fileError{name: name, err: err}
	}
	return doc, nil
}

// fileError names the file a parse failure came from without producing a
// second "markup: " in the middle of the message. Every error in this
// package leads with that prefix, and a control's failures should read
// the same whether they came from parsing the file or from instantiating
// it: "markup: card.gooey: …".
type fileError struct {
	name string
	err  error
}

func (e *fileError) Error() string {
	return "markup: " + e.name + ": " + strings.TrimPrefix(e.err.Error(), "markup: ")
}

func (e *fileError) Unwrap() error { return e.err }

// armScope is the <Frozen AllowError> bookkeeping for one build: what
// has been armed, what a nested scope may only read, what it recorded,
// and what has not been armed yet.
//
// ONE STRUCT BECAUSE THE FOUR TRAVEL TOGETHER, and that is a conclusion
// from this package's own history rather than tidiness. Three seams
// carry this state across a scope boundary — document.build, control()
// in usercontrol.go, and the ItemsView row factory — and rounds five
// through nine of #459's review were each ONE of those seams missing ONE
// member: arms.sinks not crossing the control boundary, then arms.outer
// and the nested record not crossing it either, then the pending arms.
// Every one of those was silent, because a missing member reads as "this
// scope armed nothing", which is also what a correct empty scope reads
// as. Grouped, control() is a single assignment that cannot omit a
// member, and the row factory's deliberate divergence is one visible
// construction instead of four lines somebody has to notice are four.
type armScope struct {
	// sinks is the set of *prop.Property[string] already armed as a
	// <Frozen AllowError> target in the CURRENT scope, mapped to the
	// attribute text that armed it.
	//
	// Two <Frozen> binding one sink is a load error because they would
	// erase each other: each arm publishes its own transitions, so the
	// parseable one going "Focus" -> "Hover" writes "" over the other's
	// live failure, and the other's computed is clean so it never
	// republishes. The subtree stays sealed and the reader shows nothing
	// — #424's exact symptom, one page-shape over.
	//
	// PAGE-WIDE but per top-level build: a nested Load inherits the
	// outermost map (so two controls sharing a sink are still caught),
	// while a rebuild against the same Context — the os.DirFS watcher,
	// the designer — starts clean instead of refusing its own previous
	// generation. document.build owns that scoping.
	sinks map[*prop.Property[string]]string
	// allows is the set of properties some <Frozen> in this scope READS
	// as its allow set, mapped to the attribute text that read it.
	//
	// It is the other half of the sinks question and it was missing.
	// aliasesSink refuses `<Frozen Allow="{{.X}}" AllowError="{{.X}}">`
	// because one element cannot publish into the set it just read — but
	// it is called with THIS element's Allow, so the same erasure one
	// element over was not refused at all:
	//
	//	<Frozen Allow="{{.A}}" AllowError="{{.B}}"> … </Frozen>
	//	<Frozen Allow="{{.B}}" AllowError="{{.C}}"> … </Frozen>
	//
	// Measured on the parent commit: build error nil, and B went "Hover"
	// -> "" during Build. B is the second element's allow set, so the
	// second subtree is reconfigured behind the author's back — and
	// gooey.ParseAllow("") returns AllowNone with a NIL error, so C, the
	// second element's own failure channel, has nothing to publish. A
	// subtree sealed to everything, no load error, no runtime message,
	// nothing on any channel: #424's exact symptom manufactured by the
	// framework, from a page that spells its guards correctly by every
	// rule the reference states.
	//
	// The two documented "rules the author keeps" do not cover it —
	// both are about SINKS being shared, and this is a correctly unique
	// sink that happens to be somebody else's source. Raised in review
	// of #459.
	allows map[*prop.Property[string]]string
	// outer is the map a NESTED scope must also check but must not write
	// to. Today its one setter is the ItemsView row factory, whose sinks
	// map is deliberately row-local: the factory runs per row
	// realization and never unregisters, so a shared map would
	// accumulate an entry per row and refuse the list's own second row.
	//
	// Row-local registration alone left a page-versus-row collision with
	// nobody looking, and it erases at LOAD: a <Frozen> on the page and a
	// <Frozen> in an item template can arm the same handle — measured,
	// with the page's message going to "" inside Build — because a
	// projection may hand every row the page's own property.
	// components/itemsview.go returns a *prop.Property[string] found in a
	// row map straight through, so "each row carries its own handle" is a
	// fact about the projection and not something this package enforces.
	// Splitting check from registration refuses that shape and keeps row
	// reuse working. Raised in review of #459.
	outer map[*prop.Property[string]]string
	// nested is where a NESTED scope records what it armed, so the
	// page-versus-row collision is judged ONCE at the end of the document
	// build instead of at the moment of the arm.
	//
	// Checking outer at the moment of the arm was the first fix and it is
	// DOCUMENT-ORDER DEPENDENT: outer is the page's live map, so a row
	// realized after the page's <Frozen> sees it and a row realized
	// before does not — and ItemsView.Validate realizes one throwaway row
	// DURING the <ItemsView> build. Put the <Frozen> below the list and
	// the collision loads clean; put it above and the same document is
	// refused. A guard whose answer depends on which line the author
	// typed first is not a guard. Raised in review of #459.
	//
	// A POINTER TO A STRUCT WITH A FLAG, not a bare map, and the flag is
	// what stops it leaking. The row factory runs per realization and
	// never unregisters, which is the whole reason sinks is row-local; a
	// shared map written on every scroll would grow without bound. open
	// is true only while the outermost document.build is on the stack, so
	// scroll-time rows record nothing — their collision surfaces through
	// the list's Err(), where every other scroll-time load error already
	// does.
	//
	// HALF OF THAT IS UNPINNED, deliberately, and this is the honest
	// statement of which half. nestedArms.record honouring the flag is
	// pinned by TestTheNestedRecordCloses. document.build actually
	// CLOSING the record is not: deleting that line is measured silent
	// against the whole package, because nothing reads the record after
	// the build returns and the pointer the row factory captured is
	// reachable from no test. The mutation is equivalent in every answer
	// the package gives; it differs only in a map that grows for the
	// life of the process. What would make it falsifiable is a reader
	// after the build — and adding one so a test could exist would be
	// inventing the very coupling the flag exists to avoid.
	nested *nestedArms
	// pending collects the AllowError arms an in-flight build has asked
	// for, so that NO ARM SURVIVES A BUILD THAT FAILS.
	//
	// armAllowError does two irreversible things: it registers an
	// OnInvalidate hook, and it primes by publishing into the caller's
	// property. Both used to run the moment a <Frozen AllowError=…> was
	// built, so a load error anywhere after it — the duplicate-sink
	// refusal three lines down, a bad attribute in the next element,
	// anything — returned an error to a caller whose viewmodel had
	// already been written, and left an observer subscribed to a subtree
	// that was never handed back. Every later change to that Frozen's
	// Allow then posted another Set into the caller's handle, from a page
	// that does not exist, with nothing left holding a reference that
	// could unregister it.
	//
	// The seam is document.build's `outermost`, which is the only place
	// that knows the whole build succeeded. A ROW GETS ITS OWN, built by
	// the factory: a row is a build that can fail like any other, and the
	// page's carrier answers the wrong question for it. Raised in review
	// of #459.
	pending *deferredArms
}

// deferredArms is arms.pending's carrier: the arms collected during one
// build, run only if it returns a tree.
//
// `open` is what makes it safe to share with a Context that outlives the
// build. It is READ, not just written: inFlight is how the ItemsView row
// factory tells the load-time probe from a real row. What `open` no
// longer decides is whether an arm happens at all — see arm.
type deferredArms struct {
	open bool
	fns  []func()
}

// arm defers fn to the end of the build if one is collecting, and runs
// it NOW if none is. Either way the arm happens, and that totality is
// the contract.
//
// It used to be spelled `if !add(arm) { arm() }` at the call site, with
// four comments — here, on the field, on the type, and above the capture
// in itemsview.go — describing the immediate branch as THE RUNTIME PATH
// for an ItemsView row realized after the page was built. That has not
// been true since the row factory got a carrier of its own: every
// <Frozen AllowError> this package builds is built inside an OPEN
// carrier, the page's from document.build or the row's from the factory,
// so the immediate path is measured UNREACHABLE — replacing the whole
// body with a bare append leaves ./markup green.
//
// It stays, and moves in here, for two reasons. The alternative for a
// nil or closed carrier is to drop the arm SILENTLY, which is the leak
// class arms.pending exists to refuse and would be the failure mode of
// whatever call site is added next. And a total function states that in
// one place instead of asking every call site to remember the other
// half. Raised in review of #459.
func (a *deferredArms) arm(fn func()) {
	if a == nil || !a.open {
		fn()
		return
	}
	a.fns = append(a.fns, fn)
}

// inFlight reports whether a build is still collecting. It is how an
// ItemsView row tells ItemsView.Validate's throwaway probe — realized
// while the page build is open — from a real row, which the composer
// realizes only after Build has returned. Nil-safe for the same reason
// arm is.
func (a *deferredArms) inFlight() bool { return a != nil && a.open }

// run performs the collected arms in the order they were asked for, so
// the priming publishes land in document order — the order they landed in
// when each arm ran where it was built.
func (a *deferredArms) run() {
	if a == nil {
		return
	}
	for _, fn := range a.fns {
		fn()
	}
	a.fns = nil
}

// nestedArms is arms.nested's carrier. See the field for why it is a
// pointer and why it carries a flag.
type nestedArms struct {
	open bool
	m    map[*prop.Property[string]]string
}

// record notes a nested arm, if the document build is still open, and
// REPORTS a second nested arm on the same sink.
//
// It used to drop the duplicate on the floor, and that was the collision
// one scope further out than collide reaches. Two <ItemsView> item
// templates on one page, each arming the same page-owned handle, are two
// NESTED arms and neither is in the page's map — so collide sees nothing
// and the two erase each other at runtime, which is the whole failure
// armScope.sinks exists to refuse. Both are catchable at load,
// because ItemsView.Validate realizes one throwaway row per list DURING
// the build, so both arms land while open is true and both raw texts are
// in n.m's hand at the moment of the second.
//
// "First raw wins" survives, for the MESSAGE only: the error names the
// arm already recorded, the way the arms.sinks refusal does.
// Raised in review of #459.
func (n *nestedArms) record(sink *prop.Property[string], raw string) (was string, dup bool) {
	if n == nil || !n.open {
		return "", false
	}
	if was, seen := n.m[sink]; seen {
		return was, true
	}
	n.m[sink] = raw
	return "", false
}

// collide reports the first sink armed BOTH by a nested scope and by the
// page, with the two attribute texts.
//
// Map iteration is unordered and this returns the first hit, which is
// fine because ANY hit is a load error and the message names both sides.
// It is not fine to sort for determinism and call that a fix — a
// document with two collisions has two bugs and the author fixes one at
// a time either way.
func (n *nestedArms) collide(page map[*prop.Property[string]]string) (nested, outer string, ok bool) {
	if n == nil {
		return "", "", false
	}
	for sink, raw := range n.m {
		if was, dup := page[sink]; dup {
			return raw, was, true
		}
	}
	return "", "", false
}

func (d *document) build(ctx *Context) (gooey.Component, error) {
	// The namespace table belongs to THIS document for the duration of
	// THIS build, and is then restored. Nested Loads (a UserControl
	// instantiated mid-build) would otherwise leave the child's table
	// installed on a shared context, and the page's later siblings would
	// resolve prefixes — that is, capabilities — against the wrong
	// document. Save/restore makes that impossible however a setup func
	// chooses to build its context.
	prev := ctx.ns
	ctx.ns = d.ns
	defer func() { ctx.ns = prev }()

	// The catalog memo has the SAME lifetime and the same reason. It is
	// an assembly of ctx.Elements, ctx.Components and the builtins, so
	// it is stable for one build and not across two — and a nested Load
	// may carry a different Context.Elements entirely. Re-armed on the
	// way in and restored on the way out, so the outer build's answer
	// survives the inner one.
	//
	// A POINTER, AND THE INDIRECTION IS THE ARMING. Non-nil means "a
	// build is running, fill me"; nil means there is no build and
	// catalog assembles fresh every time. A plain slice could not say
	// that — filling it lazily from a call made OUTSIDE any build left
	// a memo nothing would ever clear, so an element registered
	// afterwards was missing from the next answer. Found by
	// TestTheCatalogMemoDoesNotOutliveItsBuild, which was written for
	// the restore and caught this instead. Empty-but-armed is the
	// unfilled state, so the first asker inside a build still pays one
	// assembly and a build that never asks pays none. See
	// Context.catalog for what it costs without this. Raised in review
	// of #486.
	prevCat := ctx.catalogNoIncludes
	ctx.catalogNoIncludes = new([]ElementSpec)
	defer func() { ctx.catalogNoIncludes = prevCat }()

	// THE WHOLE ARM SCOPE, saved and restored as ONE VALUE. It is
	// page-wide and per top-level build: a nil sinks map means this is
	// the outermost document, so it gets a fresh scope, while a nested
	// Load finds it non-nil and shares it — which is what makes two
	// controls binding one sink collide. Restoring the struct leaves the
	// field as this build found it, so the next rebuild against this
	// same Context does not refuse what it armed last time.
	//
	// The record and the pending arms share that lifetime exactly, and
	// they are CLOSED IN THE DEFER rather than after the run below: a
	// Context outlives its build, so an ItemsView factory realizing a
	// row later must find them closed however the build ended.
	prevArms := ctx.arms
	outermost := prevArms.sinks == nil
	if outermost {
		ctx.arms.sinks = map[*prop.Property[string]]string{}
		ctx.arms.allows = map[*prop.Property[string]]string{}
		ctx.arms.nested = &nestedArms{open: true, m: map[*prop.Property[string]]string{}}
		ctx.arms.pending = &deferredArms{open: true}
	}
	nested, pending := ctx.arms.nested, ctx.arms.pending
	defer func() {
		if outermost {
			if nested != nil {
				nested.open = false
			}
			if pending != nil {
				pending.open = false
			}
		}
		ctx.arms = prevArms
	}()

	if ctx.Named == nil {
		ctx.Named = map[string]gooey.Component{}
	}
	// The document's own scope, pushed for this build and popped after —
	// the same save/restore the xmlns table above gets, and for the same
	// reason: a control instantiated mid-build must not leave its scope
	// installed on a shared context.
	pop, err := ctx.pushDocumentResources(d.res)
	if err != nil {
		return nil, err
	}
	defer pop()

	root, err := build(d.content, ctx)
	if err != nil || !outermost {
		return root, err
	}
	// THE PAGE-VERSUS-ROW JUDGEMENT, deferred to here and nowhere
	// earlier. By now everything the page armed is in arms.sinks and
	// everything a nested scope armed is in the record, so the answer
	// cannot depend on which of the two the author wrote first — which
	// is exactly what it depended on before. Raised in review of #459.
	if inner, outer, dup := nested.collide(ctx.arms.sinks); dup {
		return nil, fmt.Errorf(
			"markup: <Frozen AllowError=%q> inside an item template and "+
				"<Frozen AllowError=%q> on the page arm the same property — two sealed "+
				"subtrees writing one channel erase each other's message, and the row's "+
				"priming publish erases the page's during Build, leaving a subtree "+
				"sealed with nothing to show for it. Give the template its own handle "+
				"through the projection", inner, outer)
	}
	// THE ALLOW-VERSUS-SINK JUDGEMENT, in the same place and for the
	// same reason. One <Frozen>'s failure channel must not be another
	// <Frozen>'s allow set: the arm's priming publish writes the parse
	// result into it during Build, so the second element's set is
	// replaced with "" before the UI is live, and ParseAllow("") is
	// AllowNone with a NIL error — a subtree sealed to everything with
	// nothing on any channel to say so.
	//
	// END-OF-BUILD, NOT AT THE ARM, and that is the same lesson round
	// six learned for the page-versus-row check: the sink can be armed
	// before the other element binds Allow to it, so an at-the-arm check
	// would refuse one document order and accept the other. A guard
	// whose answer depends on which line the author typed first is not a
	// guard.
	//
	// The intra-element spelling never reaches here — aliasesSink
	// refuses it before the arm is recorded — so any collision found now
	// is across two elements, which is what the message says.
	for sink, raw := range ctx.arms.sinks {
		if path, ok := ctx.arms.allows[sink]; ok {
			return nil, fmt.Errorf(
				"markup: <Frozen AllowError=%q> publishes into .%s, which another "+
					"<Frozen> on this page reads as its Allow set — the priming publish "+
					"replaces that set with the parse message during Build, and an empty "+
					"set parses as ALLOW NOTHING with no error, so the other subtree "+
					"seals to everything and its own AllowError has nothing to report. "+
					"Give the failure channel a handle no allow set uses", raw, path)
		}
	}
	// THE ARMS, and only now. Every error path above returns without
	// reaching this line, which is the whole mechanism: a build that does
	// not produce a tree does not produce a subscription or a publish
	// either. Raised in review of #459.
	pending.run()
	return root, nil
}

// Build parses markup and constructs the component tree.
func Build(src []byte, ctx *Context) (gooey.Component, error) {
	// THE SAME PRE-PARSE CHECK Load runs, because this is the other
	// public way in and the ambiguity it refuses belongs to the
	// CONTEXT rather than to the document. It was wired into Load
	// alone, so a host that registered a mismatched key and built from
	// bytes still got the map-order-dependent grant — measured, Build
	// answered nil where Load named the key.
	// TestBothEntryPointsRefuseAMismatchedElementName is what keeps the
	// two in step. Raised in review of #486.
	if err := ctx.checkElementNames(); err != nil {
		return nil, err
	}
	doc, err := parseDocument(src)
	if err != nil {
		return nil, err
	}
	if err := doc.checkPagePackages(ctx); err != nil {
		return nil, err
	}
	return doc.build(ctx)
}

// Parse reads src into its element tree without building anything, so a
// host can inspect the elements a document uses as they are written. The
// root is the <Gooey> element; its parse errors are Build's. It does not
// run checkElementNames, so it says nothing about the context.
func Parse(src []byte) (Element, error) {
	root, _, err := parse(src)
	return root, err
}

// Namespaces returns src's xmlns prefix → URI table: every prefixed
// declaration, on any element, merged in document order. It is the
// table Build resolves the prefix of a {{prefix:Func …}} expression
// through. Its parse errors are Parse's.
func Namespaces(src []byte) (map[string]string, error) {
	_, ns, err := parse(src)
	return ns, err
}

// Find retrieves a named component with its concrete type.
func Find[T gooey.Component](ctx *Context, name string) (T, error) {
	var zero T
	w, ok := ctx.Named[name]
	if !ok {
		return zero, fmt.Errorf("markup: no element named %q", name)
	}
	t, ok := w.(T)
	if !ok {
		return zero, fmt.Errorf("markup: element %q is %T, not %T", name, w, zero)
	}
	return t, nil
}

// Load reads and builds a markup file from any fs.FS — os.DirFS in
// dev, embed.FS in release; the loader cannot tell the difference.
//
// The name is resolved through Context.Variant first, so a page with a
// protocol-specific sibling gets it and one without is unaffected.
func Load(fsys fs.FS, name string, ctx *Context) (gooey.Component, error) {
	// Before anything is parsed: a registered element whose map key and
	// Name disagree makes the grant vocabulary ambiguous, and the
	// ambiguity resolves by map order. Saying so here costs one pass
	// over a small map and turns a nondeterministic wrong answer into a
	// sentence naming the offending key.
	if err := ctx.checkElementNames(); err != nil {
		return nil, err
	}
	name = resolveVariant(fsys, name, ctx.Variant)
	doc, err := loadDocument(fsys, name)
	if err != nil {
		return nil, err
	}
	if err := doc.checkPagePackages(ctx); err != nil {
		return nil, err
	}
	prev := ctx.fsys
	ctx.fsys = fsys
	defer func() { ctx.fsys = prev }()
	return doc.build(ctx)
}

// assets is the FS literal asset paths (Image Src) resolve against: the
// FS the document was loaded from, else the Includes FS — a tree built
// from raw bytes still has a natural place for its pictures to live.
func (ctx *Context) assets() fs.FS {
	if ctx.fsys != nil {
		return ctx.fsys
	}
	return ctx.Includes
}

// Watch polls name's ModTime in fsys and, on change, rebuilds the tree and
// calls swap with it. Parse/build errors leave the current tree in place.
// On an immutable FS (embed.FS reports constant zero ModTimes) this is a
// natural no-op — the same call works in dev and release.
//
// post must run its argument on the UI goroutine: Dispatcher.Post, or a
// channel the loop reads. The rebuild AND swap both run through it, because
// a build resolves bindings and writes ctx, and neither may happen on the
// polling goroutine (#609).
//
// Call the returned stop function on the UI goroutine. After it returns,
// swap is never called again, even for a rebuild already posted. It does
// not join the polling goroutine: a post that blocks until the loop reads
// it would deadlock against the loop waiting here.
func Watch(fsys fs.FS, name string, ctx *Context, post func(func()), swap func(gooey.Component)) func() {
	stopped := false // read and written on the UI goroutine only
	stopPoll := WatchAll(fsys, []string{name}, func() {
		post(func() {
			if stopped {
				return
			}
			ctx.Named = map[string]gooey.Component{}
			ctx.Declared = nil
			w, err := Load(fsys, name, ctx)
			if err != nil {
				return // keep the old tree on bad edits
			}
			swap(w)
		})
	})
	return func() {
		stopped = true
		stopPoll()
	}
}

// parse builds the element tree and, alongside it, the document's xmlns
// prefix → URI table. encoding/xml resolves prefixes on *element* names
// but hands namespace declarations back as ordinary attributes
// (xmlns:net="…" arrives as Space="xmlns", Local="net"), so the mapping
// is tracked here rather than read off the tokens. Declarations are kept
// out of Attrs — they configure the document, they are not properties.
func parse(src []byte) (Element, map[string]string, error) {
	dec := xml.NewDecoder(strings.NewReader(string(src)))
	ns := map[string]string{}
	var stack []*Element
	var root *Element
	for {
		// The position BEFORE Token is where the token starts: the
		// whitespace before a tag is its own CharData token. Read after
		// Token, it is where the token ends, which for a start tag with
		// a multi-line attribute list is the line of its closing '>'.
		line, _ := dec.InputPos()
		off := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// An *xml.SyntaxError already names its line. Returning it,
			// rather than breaking out as this loop once did, is what
			// keeps a mid-tree typo from surfacing as "no root element"
			// and a typo after the root from loading at all (#590).
			return Element{}, nil, fmt.Errorf("markup: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) == 0 && root != nil {
				return Element{}, nil, fmt.Errorf("markup: line %d: a second top-level element <%s> after <%s>; a document has exactly one root", line, t.Name.Local, root.Name)
			}
			e := Element{Name: t.Name.Local, Space: t.Name.Space, Attrs: map[string]string{}}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" && a.Value == "" {
					return Element{}, nil, fmt.Errorf("markup: <%s xmlns:%s=\"\">: namespace prefix %q cannot be empty", t.Name.Local, a.Name.Local, a.Name.Local)
				}
			}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" {
					ns[a.Name.Local] = a.Value
					continue
				}
				if a.Name.Space == "" && a.Name.Local == "xmlns" {
					continue // the default namespace is decorative versioning
				}
				if a.Name.Space != "" {
					return Element{}, nil, namespacedAttrError(t.Name.Local, a)
				}
				e.Attrs[a.Name.Local] = a.Value
			}
			stack = append(stack, &e)
		case xml.EndElement:
			e := stack[len(stack)-1]
			// stack is a LOCAL parse stack whose last reference dies
			// with this function, so the high-water mark is freed with
			// the slice itself at return. Not spelled as the
			// `retains nothing:` escape — the guard skips a local
			// before it reads one, so the marker was inert here and
			// pre-armed for the day the slice becomes a field. Raised
			// in review of #456.
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				root = e
			} else {
				p := stack[len(stack)-1]
				if strings.Contains(e.Name, ".") {
					if err := attachProp(p, e); err != nil {
						return Element{}, nil, err
					}
					continue
				}
				// The parent's name travels with the child so an
				// attached property can be checked against the parent
				// that actually contributes it: Canvas.Left is
				// meaningful under a <Canvas> and nowhere else.
				e.parent = p.Name
				p.Children = append(p.Children, *e)
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
				continue
			}
			// encoding/xml does not check text outside the root: it is
			// an ordinary CharData token with no error, so a stray word
			// after </Gooey> loaded until this check (#590 review). A
			// byte-order mark is not content at byte 0 only; anywhere
			// else it is text like any other. Whitespace here is XML's
			// own set (XML 1.0 section 2.3), not unicode.IsSpace: a
			// no-break space is content. One cutset for both the check
			// and the line count keeps the line on the text it names.
			const xmlSpace = " \t\r\n"
			text := string(t)
			if off == 0 {
				text = strings.TrimPrefix(text, "\ufeff")
			}
			if body := strings.TrimLeft(text, xmlSpace); body != "" {
				at := line + strings.Count(text[:len(text)-len(body)], "\n")
				first, _, _ := strings.Cut(body, "\n")
				return Element{}, nil, fmt.Errorf("markup: line %d: text outside the root element: %q", at, strings.TrimRight(first, xmlSpace))
			}
		}
	}
	if root == nil {
		return Element{}, nil, fmt.Errorf("markup: no root element")
	}
	return *root, ns, nil
}

// namespacedAttrError refuses a prefixed attribute, and the two
// spellings it names the attribute with are a CONTRACT rather than
// formatting: xml:local for the XML namespace, {uri}local for anything
// else.
//
// apps/wysiwyg keeps a second copy of exactly this rule
// (namespacedAttrName, main.go), because markup does not export it and
// the editor is a nested module that cannot reach in. The copy is
// downstream: markup can change its spelling and every check stays
// green, since CI vets the app modules without running their suites. So the
// tripwire has to be in this module, and it is
// TestNamespacedAttributesAreLoadErrors — whose arms spell out both
// forms. Changing either one means changing the copy in the same
// commit. Raised in review of #501.
func namespacedAttrError(element string, attr xml.Attr) error {
	name := attr.Name.Local
	if attr.Name.Space == "http://www.w3.org/XML/1998/namespace" {
		name = "xml:" + name
	} else {
		name = "{" + attr.Name.Space + "}" + name
	}
	return fmt.Errorf("markup: <%s %s=%q>: namespaced attributes are not supported; use an unprefixed attribute", element, name, attr.Value)
}

// attachProp files a dotted element as a property of its parent. The
// prefix must name the parent — <ItemsView.ItemTemplate> is only legal
// inside an <ItemsView> — which is what keeps the syntax readable: the
// dot says "this is not a child, it is a slot on the element around it",
// and naming the wrong owner is a typo the load must catch.
func attachProp(parent, e *Element) error {
	owner, name, _ := strings.Cut(e.Name, ".")
	if owner != parent.Name {
		return fmt.Errorf("markup: <%s> is a property of <%s>, not of <%s>", e.Name, owner, parent.Name)
	}
	if name == "" || strings.Contains(name, ".") {
		return fmt.Errorf("markup: <%s> is not a property name", e.Name)
	}
	// <Gooey.Packages> is the exception: its attributes are refused by
	// readPackages (packages.go), with the spec's own message.
	if len(e.Attrs) > 0 && e.Name != "Gooey.Packages" {
		return fmt.Errorf("markup: <%s> takes no attributes; it is a slot, not an element", e.Name)
	}
	if _, dup := parent.Props[name]; dup {
		return fmt.Errorf("markup: <%s> given twice", e.Name)
	}
	if parent.Props == nil {
		parent.Props = map[string]Element{}
	}
	parent.Props[name] = *e
	return nil
}

// propElements declares which property elements each builtin accepts.
// The declaration is the point: an unknown one is a LOAD error, so
// <Grid.ItemTemplate> is a typo you hear about at startup rather than a
// child that silently disappeared.
var propElements = map[string]map[string]bool{
	"ItemsView": {"ItemTemplate": true},
	"ToastHost": {"ToastTemplate": true},
	"StatusBar": {"Left": true, "Center": true, "Right": true},
	"Companion": {"Args": true, "Env": true},
}

// checkProps rejects property elements the element cannot accept. A
// registered custom component is exempt — its builder receives the raw
// Element and decides for itself, the same latitude it has with
// attributes.
func checkProps(e Element, ctx *Context) error {
	if len(e.Props) == 0 {
		return nil
	}
	if _, custom := ctx.Components[e.Name]; custom {
		return nil
	}
	allowed := propElements[e.Name]
	names := make([]string, 0, len(e.Props))
	for name := range e.Props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// <X.Behaviors> is universal: every element may carry the
		// attachment slot (buildChildren consumes it), the same way every
		// element may carry bare non-visual children. <X.Resources> is
		// universal for the same reason: it is an ELEMENT-level slot, like
		// Name and the layout attributes, and no builder ever sees it.
		if name == "Behaviors" || name == "Resources" {
			continue
		}
		if !allowed[name] {
			return fmt.Errorf("markup: <%s> does not accept the property element <%s.%s>", e.Name, e.Name, name)
		}
	}
	return nil
}

func build(e Element, ctx *Context) (gooey.Component, error) {
	if e.Space == XNamespace {
		return nil, fmt.Errorf("markup: <x:%s> must be a direct child of the root <Gooey>: declarations define the control's type, so they belong on the type, not inside its content", e.Name)
	}
	if err := checkProps(e, ctx); err != nil {
		return nil, err
	}
	// The element's own <X.Resources> covers the element itself and
	// everything built beneath it — children build inside buildComponent
	// — and is popped on the way out. That is what makes shadowing
	// LEXICAL rather than a priority number.
	pop, err := ctx.pushResources(e.Props["Resources"])
	if err != nil {
		return nil, err
	}
	defer pop()

	// A MISPLACED ELEMENT'S ATTRIBUTE FAULT IS HELD, NOT DROPPED. See
	// deferredFault: checkAttrs runs before Build, so the placement
	// diagnosis has not been produced yet and cannot be compared against.
	// Holding lets Build speak first and still reports the attribute when
	// Build says nothing at all.
	var held error
	if err := checkAttrs(e, ctx, false); err != nil {
		var d deferredFault
		if errors.As(err, &d) {
			held = d.err
		} else {
			return nil, err
		}
	}
	w, err := buildComponent(e, ctx)
	if err != nil {
		return nil, err
	}
	if held != nil {
		return nil, held
	}
	if err := applyLayout(e, w, ctx); err != nil {
		return nil, err
	}
	applyStyleName(e, w, ctx)
	if err := applyTooltipShorthand(e, w, ctx); err != nil {
		return nil, err
	}
	return w, nil
}

// applyTooltipShorthand is the Tooltip="..." attribute every element
// accepts: sugar for a child <Tooltip Text="..."/>, attached the same
// way. Like the layout attributes it belongs to the ELEMENT, not to the
// component's own attribute vocabulary, which is why it is applied here
// beside applyLayout and filtered from control pass-through.
func applyTooltipShorthand(e Element, w gooey.Component, ctx *Context) error {
	raw, ok := e.Attrs["Tooltip"]
	if !ok || raw == "" {
		return nil
	}
	text, err := literalOrBound(raw, ctx)
	if err != nil {
		return err
	}
	a, ok := w.(gooey.Attacher)
	if !ok {
		return fmt.Errorf("markup: <%s Tooltip=%q>: <%s> cannot host attachments", e.Name, raw, e.Name)
	}
	a.Attach(&components.Tooltip{Text: text})
	return nil
}

// applyLayout maps the FrameworkElement attributes — and the Grid.*
// attached-property syntax — onto the component's Layout. Visibility is
// the one layout attribute that binds (ctx is here for it): the three
// literal names keep parsing exactly as before, and a {{...}} expression
// resolves to a live handle at build time, lvalue semantics like every
// other binding.
func applyLayout(e Element, w gooey.Component, ctx *Context) error {
	// NOTHING WAS BUILT IS ITS OWN SENTENCE, ON EVERY DOCUMENT. A Build
	// returning (nil, nil) hands this function a nil gooey.Component,
	// and the type assertion below answers the same ok=false a real
	// Layout-less value does — so the refusal said "embed gooey.Base
	// in what <Nada> builds" about an element that builds nothing, a
	// remedy naming an edit that cannot be made.
	//
	// IT WAS SCOPED TO DOCUMENTS THAT WROTE A LAYOUT ATTRIBUTE, on the
	// reasoning that a nil Build without one is somebody else's
	// diagnosis. Nobody else diagnoses it. Measured in review of #486:
	//
	//	<Gooey><VStack><Nada/></VStack></Gooey>
	//	  Build   -> err=<nil>, root=*components.VStack
	//	  Measure -> PANIC: invalid memory address or nil pointer
	//	             dereference
	//	<Gooey><Nada/></Gooey>
	//	  Build   -> err=<nil>, root=nil   handed to App.Run as the root
	//
	// So the scope was silence dressed as delegation, which is the
	// failure mode this whole branch is about. A Build that returns
	// neither a component nor an error is a HOST bug on every document
	// — the same class noBuild turns into a sentence two functions up,
	// reached by the other door — and the layout attributes, when there
	// are any, only sharpen the sentence. Raised in review of #486.
	if w == nil {
		named := layoutNamesIn(e.Attrs)
		if len(named) == 0 {
			return fmt.Errorf("markup: <%s>: this element's Build returned no "+
				"component and no error, so there is nothing to place. Fix "+
				"<%s>'s Build to return a component or an error", e.Name, e.Name)
		}
		return fmt.Errorf("markup: <%s %s=%q>: this element's Build returned no "+
			"component at all, so %s can be applied to nothing. Fix <%s>'s "+
			"Build to return a component or an error",
			e.Name, named[0], e.Attrs[named[0]], strings.Join(named, ", "), e.Name)
	}
	hl, ok := w.(gooey.HasLayout)
	if !ok {
		// A COMPONENT WITH NO LAYOUT REFUSES THE ATTRIBUTES RATHER THAN
		// DROPPING THEM. This returned nil, so <Thing Margin="2"
		// Grid.Row="0"/> loaded and meant nothing whenever Thing's
		// Build returned a component that does not embed Base —
		// accepted, dropped, reported nowhere, which is this package's
		// definition of the defect. The attribute check cannot answer
		// it: TakesLayout reads a catalog spec, and whether the built
		// value implements gooey.HasLayout is known only here, after
		// Build has run. Raised in review of #486, on the round that
		// let an unknowable def through the check.
		// A NAME THE ELEMENT DECLARES IS ITS OWN, and skipping it is
		// the difference between a refusal and a lie. layoutOnlyName
		// answers off a fixed table, so it says "Width" about a def
		// that declares Width in its Attrs and reads e.Attrs["Width"]
		// in its own Build — the attribute IS applied, and the remedy
		// this error prescribes ("Remove Width") breaks a working
		// element. That is the walk-from-a-refusal-into-a-worse-
		// document shape the remedy discipline in this file exists to
		// stop, arriving in the one place where the refusal is new.
		//
		// The collision is not hypothetical: Height sits in both
		// tables on <Sparkline> in this tree today. Raised in review
		// of #486.
		//
		// AND A SURFACE THAT IS NOT ENUMERABLE CANNOT SETTLE IT AT ALL,
		// which is why the whole refusal is gated on AttrsKnown. The
		// exemption above reads spec.Attrs, and that set is empty for a
		// Context.Elements def with Known:false or Opaque and does not
		// resolve at all for a Context.Components builder — the two
		// surfaces the refusal was NEW for. Measured in review of #486
		// round 12: a Known:false def whose Build reads
		// e.Attrs["Width"] was refused with "Width would be accepted
		// and never applied" while the builder demonstrably read "7".
		//
		// "Accepted and never applied" is a claim about who reads the
		// name, and only an exhaustive Attrs makes it checkable.
		// AttrsKnown is exactly that field, and gating on it is the
		// rule checkAttrs already follows for the same reason. The
		// silent drop stays open on the non-enumerable surfaces, and
		// that is the honest trade: a false load error whose remedy
		// breaks a working element is worse than the drop it replaces.
		// Tracked in #550.
		spec, specOK := ctx.spec(e.Name)
		if !specOK || !spec.AttrsKnown {
			return nil
		}
		declared := map[string]bool{}
		for _, a := range spec.Attrs {
			declared[a.Name] = true
		}
		var dropped []string
		for k := range e.Attrs {
			if layoutOnlyName(k) && !declared[k] {
				dropped = append(dropped, k)
			}
		}
		if len(dropped) == 0 {
			return nil
		}
		sort.Strings(dropped)
		return fmt.Errorf("markup: <%s %s=%q>: this element builds a component "+
			"with no Layout, so %s would be accepted and never applied. Remove "+
			"%s, or embed gooey.Base in what <%s> builds",
			e.Name, dropped[0], e.Attrs[dropped[0]], strings.Join(dropped, ", "),
			strings.Join(dropped, ", "), e.Name)
	}
	l := hl.LayoutProps()
	for k, v := range e.Attrs {
		// THE UNIVERSAL LITERAL INTS GO THROUGH litInt, the same helper
		// every declared KindInt/BindsLiteral attribute uses, and this is
		// the table #460 was about that the first fix left alone.
		//
		// Measured before the change, on this branch: <Border Width="-3">
		// LOADED — and layout guards on l.Width > 0 (layout.go), so a
		// negative width behaves exactly as if the attribute had been
		// omitted, which is #460's own defect definition. <Border
		// Width="+3"> loaded and meant 3. <Border Width=" 3 "> was a load
		// error while <HStack Gap=" 3 "> loaded.
		//
		// Height is the sharpest case, because it sits in BOTH tables:
		// <Sparkline Height="-2"/> was refused by litInt and <Border
		// Height="-2"> loaded, and <Sparkline Height=" 2 "/> was a load
		// error EVEN THOUGH litInt trims — applyLayout read the same
		// attribute again, untrimmed, and litInt's trim was dead on it.
		//
		// Grid.* and Canvas.* are non-negative for the same reason and it
		// is stated rather than inherited: Row/Col are indices into a
		// track list and RowSpan/ColSpan are counts, so a negative
		// addresses no cell; Left/Top are an offset from the Canvas's own
		// top-left, so a negative one puts the child outside the rect
		// that clips it — a silent drop rather than a placement. Nothing
		// in this tree writes one, checked before the change.
		if p := layoutInt(l, k); p != nil {
			n, err := litInt(e, k)
			if err != nil {
				// litInt's message already names the element, the
				// attribute, the raw value and the consequence. The wrap
				// below would repeat the first three.
				return err
			}
			*p = n
			continue
		}
		var err error
		switch k {
		case "Margin":
			// thickness, not parseThickness: the generic wrap below
			// names the attribute and the value and NOT the element, so
			// a document with a dozen <Border>s reported "attribute
			// Margin=\"x\"" and left the author to find which one.
			// litInt three lines up does not have that problem, and
			// Margin is the same grammar. Raised in review of #470.
			var t gooey.Thickness
			if t, err = thickness(e, k, v); err != nil {
				return err
			}
			l.Margin = t
		case "HAlign":
			l.HAlign, err = parseAlign(v)
		case "VAlign":
			l.VAlign, err = parseAlign(v)
		case "Visibility":
			// isCondExpr is asked here and not left to bindVisibility
			// because THIS is the fork between "resolve a handle" and
			// "parse the word Visible": without it a conditional falls
			// through to parseVisibility and fails as an unknown
			// visibility word, naming the wrong grammar in the error.
			if bindRe.MatchString(v) || isCondExpr(v) {
				// The bind error carries its own element context; the
				// generic attribute wrap below would only repeat it.
				if err := bindVisibility(e, ctx, l, v); err != nil {
					return err
				}
				continue
			}
			l.Visibility, err = parseVisibility(v)
		}
		if err != nil {
			return fmt.Errorf("markup: attribute %s=%q: %w", k, v, err)
		}
	}
	return nil
}

// layoutInt is the field a universal literal int attribute writes, or nil
// when the name is not one.
//
// A pointer rather than a second switch in applyLayout: the point is that
// all eight share ONE grammar, and two switches over the same eight names
// is how one of them comes to be edited without the other. It is also
// what lets the sweep in bindsweep_test.go derive the list from this
// function rather than repeating it.
func layoutInt(l *gooey.Layout, name string) *int {
	switch name {
	case "Width":
		return &l.Width
	case "Height":
		return &l.Height
	case "Grid.Row":
		return &l.Row
	case "Grid.Col":
		return &l.Col
	case "Grid.RowSpan":
		return &l.RowSpan
	case "Grid.ColSpan":
		return &l.ColSpan
	case "Canvas.Left":
		return &l.Left
	case "Canvas.Top":
		return &l.Top
	}
	return nil
}

// layoutNamesIn is every layout-only name in attrs, sorted so a refusal
// reads the same on every run.
func layoutNamesIn(attrs map[string]string) []string {
	var out []string
	for k := range attrs {
		if layoutOnlyName(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// layoutOnlyName reports whether name is in the universal LAYOUT row or
// the attached properties — the names applyLayout consumes. Name and
// Tooltip are deliberately absent: both are universal but neither goes
// through the Layout, so a component with no Layout still honours them
// and refusing them would be wrong.
//
// IT IS NOT "THE ONLY CONSUMER", which is what this doc used to claim,
// and the caller is where that is settled rather than here: an element
// may DECLARE one of these names in its own Attrs and read it in its
// own Build, and this fixed table cannot see that. Height does exactly
// that on <Sparkline> in this tree. applyLayout skips declared names
// before it reports; a predicate answering off a name alone cannot.
// Raised in review of #486.
//
// It is a switch over the same names layoutInt and applyLayout's own
// switch already spell, rather than a derived set, because those two are
// where the names are defined and a third table would be the drift this
// package keeps removing. Raised in review of #486.
func layoutOnlyName(name string) bool {
	var probe gooey.Layout // layoutInt returns a field POINTER; it needs a struct
	if layoutInt(&probe, name) != nil {
		return true
	}
	switch name {
	case "Margin", "HAlign", "VAlign", "Visibility":
		return true
	}
	return false
}

// ParseThickness reads MAUI's Thickness syntax — "4", "4,2", or
// "4,2,4,2" for left,top,right,bottom — for a custom component that takes
// a Padding or an inset of its own.
//
// Exported so a component outside this package spells its padding the way
// Margin is already spelled everywhere else. A second parser would drift:
// this is the one that decides whether "1,2" means horizontal/vertical or
// left/top, and the answer has to be the same in every element.
func ParseThickness(s string) (gooey.Thickness, error) { return parseThickness(s) }

// thickness is parseThickness in the house error form: the element, the
// attribute, the raw value, and then what is wrong with it.
//
// It is a wrap rather than a second parser, for the reason ParseThickness
// is exported at all — one parser decides what "1,2" means, and a
// component outside this package spells its padding the same way. What
// the wrap adds is the half a bare string parser cannot know.
// Raised in review of #470.
func thickness(e Element, name, raw string) (gooey.Thickness, error) {
	t, err := parseThickness(raw)
	if err != nil {
		return gooey.Thickness{}, fmt.Errorf("markup: <%s %s=%q>: %w", e.Name, name, raw, err)
	}
	return t, nil
}

func parseThickness(s string) (gooey.Thickness, error) {
	// AN EMPTY VALUE IS ITS OWN SENTENCE, and it used to fall out of the
	// number reader as `"" is not a whole number of cells` — true, and
	// no help at all to an author who wrote Margin="" meaning "none".
	// litIntGrammar says the same thing about Gap="" now, in the same
	// words, because it is the same mistake. Raised in review of #470.
	if strings.TrimSpace(s) == "" {
		return gooey.Thickness{}, fmt.Errorf("%s", emptyLiteralWhy)
	}
	parts := strings.Split(s, ",")
	ns := make([]int, len(parts))
	for i, p := range parts {
		// WHICH ONE. "4,2,x,2" reported only that "x" is not a number,
		// and a four-value margin whose values are often equal gives the
		// author nothing to search for. The position is named only when
		// there is more than one, so the ordinary single value keeps the
		// shorter sentence. Raised in review of #470.
		where := ""
		if len(parts) > 1 {
			where = fmt.Sprintf(" (%s of %d)", thicknessSide(i, len(parts)), len(parts))
		}
		// THE SAME INT GRAMMAR AS EVERY OTHER LITERAL INT, and it read
		// bare strconv.Atoi until review of #470. Three consequences,
		// all silent: Margin="007" loaded and meant 7 where Gap="007" is
		// a load error, Margin="-1" placed a child outside the rect that
		// clips it, and an unreadable value leaked "strconv.Atoi:
		// parsing \"x\": invalid syntax" into a message about markup.
		n, canon, trimmed, ok := intSpelling(p)
		if !ok {
			if trimmed == "" {
				return gooey.Thickness{}, fmt.Errorf("%s%s", emptyLiteralWhy, where)
			}
			return gooey.Thickness{}, fmt.Errorf("%q is not a whole number of cells%s", trimmed, where)
		}
		if n < 0 {
			return gooey.Thickness{}, fmt.Errorf("%q%s: a margin is a gap in cells and "+
				"cannot be negative — it parses, so nothing would refuse it, and the "+
				"child is arranged outside the rect that clips it", trimmed, where)
		}
		if canon != trimmed {
			return gooey.Thickness{}, fmt.Errorf("%q is spelled %q%s — two documents "+
				"meaning the same layout should not differ in their text", trimmed, canon, where)
		}
		ns[i] = n
	}
	switch len(ns) {
	case 1:
		return gooey.M(ns[0]), nil
	case 2:
		return gooey.MH(ns[0], ns[1]), nil
	case 4:
		return gooey.Thickness{L: ns[0], T: ns[1], R: ns[2], B: ns[3]}, nil
	}
	return gooey.Thickness{}, fmt.Errorf("want 1, 2, or 4 values")
}

// thicknessSide names a position in MAUI's 1/2/4 spelling, because the
// index alone would be a fourth thing for the author to look up.
func thicknessSide(i, of int) string {
	switch of {
	case 2:
		return [...]string{"horizontal", "vertical"}[i]
	case 4:
		return [...]string{"left", "top", "right", "bottom"}[i]
	}
	return fmt.Sprintf("value %d", i+1)
}

func parseAlign(s string) (gooey.Align, error) {
	switch s {
	case "Stretch":
		return gooey.AlignStretch, nil
	case "Start":
		return gooey.AlignStart, nil
	case "Center":
		return gooey.AlignCenter, nil
	case "End":
		return gooey.AlignEnd, nil
	}
	return 0, fmt.Errorf("unknown alignment")
}

// bindVisibility resolves Visibility="{{...}}" to a live handle. Two
// handle types are accepted: *prop.Property[gooey.Visibility] for the
// full three-state surface, and *prop.Property[bool] mapped true→Visible
// / false→Collapsed — the XAML BooleanToVisibilityConverter default,
// built in because show/hide state is almost always a bool and gooey has
// no converter layer. The type switch is the whole type check, same as
// Bound: a mismatched handle is a load-time error naming both
// acceptable types.
func bindVisibility(e Element, ctx *Context, l *gooey.Layout, raw string) error {
	v, err := ctx.BindingValue(raw)
	if err != nil {
		return fmt.Errorf("markup: <%s Visibility=%q>: %w", e.Name, raw, err)
	}
	switch h := v.(type) {
	case *prop.Property[gooey.Visibility]:
		l.BindVisibility(h)
	case *prop.Property[bool]:
		l.BindVisibilityBool(h)
	default:
		return fmt.Errorf("markup: <%s Visibility=%q> is %T; need *prop.Property[gooey.Visibility] or *prop.Property[bool] (true=Visible, false=Collapsed)", e.Name, raw, v)
	}
	return nil
}

func parseVisibility(s string) (gooey.Visibility, error) {
	switch s {
	case "Visible":
		return gooey.Visible, nil
	case "Hidden":
		return gooey.Hidden, nil
	case "Collapsed":
		return gooey.Collapsed, nil
	}
	return 0, fmt.Errorf("unknown visibility")
}

// BuildChildren builds an element's children for a REGISTERED component's
// Builder, splitting them the way every builtin container gets them:
// visual children in kids, non-visual ones (KeyBindings, Tooltips,
// Companions) in attach, for the caller to return from Attachments.
//
// It exists because a Builder receives an Element whose Children are
// unbuilt markup, and until this was exported there was no way for a
// custom component to have markup children at all. The tiers that could
// — Include and UserControl — build a FILE, so their children come from
// the control's own markup rather than from the instantiation site. A
// custom container wants the opposite.
//
// A caller that ignores attach silently drops every KeyBinding written
// inside it, which is the same class of defect as dropping an unknown
// attribute: return them from Attachments, or reject them.
func BuildChildren(e Element, ctx *Context) (kids, attach []gooey.Component, err error) {
	return buildChildren(e, ctx)
}

// buildChildren builds an element's children, splitting them into the
// visual ones the parent lays out and the non-visual ones (KeyBindings)
// the framework hangs off the parent as attachments.
//
// The <X.Behaviors> property element is MAUI's explicit spelling of the
// same slot: its children are attachments only, appended to the very
// list the bare form feeds — two spellings, one downstream path. Bare
// non-visual children stay as the terse shorthand.
func buildChildren(e Element, ctx *Context) (kids, attach []gooey.Component, err error) {
	for _, c := range e.Children {
		w, err := build(c, ctx)
		if err != nil {
			return nil, nil, err
		}
		if nv, ok := w.(gooey.NonVisual); ok && nv.NonVisual() {
			attach = append(attach, w)
		} else {
			kids = append(kids, w)
		}
	}
	if b, ok := e.Props["Behaviors"]; ok {
		for _, c := range b.Children {
			w, err := build(c, ctx)
			if err != nil {
				return nil, nil, err
			}
			nv, ok := w.(gooey.NonVisual)
			if !ok || !nv.NonVisual() {
				return nil, nil, fmt.Errorf("markup: <%s.Behaviors> holds non-visual attachments only; <%s> is a visual child and belongs in <%s> itself", e.Name, c.Name, e.Name)
			}
			attach = append(attach, w)
		}
	}
	return kids, attach, nil
}

func attachAll(e Element, w gooey.Component, attach []gooey.Component) error {
	for _, x := range attach {
		// A Validate nobody wired means the host's builder does not speak
		// validation — attaching it silently would be a rule that never
		// runs.
		if v, ok := x.(*Validate); ok && v.Error == nil {
			return fmt.Errorf("markup: <%s> does not support <Validate>; it belongs on an input element with a bound text source", e.Name)
		}
		// A TypeAhead searches its host's items, so a host with no items
		// is a search that would silently never fire. Unlike Validate —
		// whose wiring is done by the host's own builder before this
		// point — the host link is made later, by the input-tree walk, so
		// the check is on the host TYPE rather than on the attachment.
		if _, ok := x.(*components.TypeAhead); ok {
			if _, list := w.(*components.ItemsView); !list {
				return fmt.Errorf("markup: <%s> does not support <TypeAhead>; it belongs on an <ItemsView>", e.Name)
			}
		}
	}
	if len(attach) == 0 {
		return nil
	}
	a, ok := w.(gooey.Attacher)
	if !ok {
		return fmt.Errorf("markup: <%s> cannot host non-visual children", e.Name)
	}
	for _, x := range attach {
		a.Attach(x)
	}
	return nil
}

// noBuild is the error for a registered element with no Build, and it
// exists because the alternative was a SEGV.
//
// A PSEUDO-ELEMENT'S NATURAL HOST DECLARATION HAS NO Build. ParsedBy
// means "declared here, read there", so a host registering a <Row> its
// <Table> parses has nothing to put in the field — and every builtin
// pseudo-element carries one only because it is a placement refusal,
// not because it builds anything. Reaching this call at all means the
// document put the element somewhere that builds its children, and
// `d.Build(e, ctx)` on a nil field panicked with a nil dereference
// inside a load. Measured while reproducing #486's finding 1:
// `<VStack><Row Label="a"/></VStack>` against a host <Row> with
// ParsedBy and no Build took the process down.
//
// It is also what makes checkAttrs' placement stand-down honest. That
// gate defers to "the element's own Build, which is about to say
// something more useful"; for a host pseudo-element there was no Build
// to defer TO, so the deferral handed a misplaced document to a panic
// rather than to a diagnosis. The sentence below is the one the gate
// promises, phrased from the catalog: the reader, and the placement
// that follows from it.
func noBuild(e Element, ctx *Context) error {
	reader := ""
	if spec, ok := ctx.spec(e.Name); ok {
		reader = spec.ParsedBy
		if reader == "" {
			reader = namingParent(spec.Name, ctx)
		}
	}
	if reader == "" {
		return fmt.Errorf("markup: <%s> builds no component of its own — Context.Elements[%q] declares no Build", e.Name, e.Name)
	}
	// THE DOCUMENT MAY ALREADY BE RIGHT, and then the placement sentence
	// prescribes no change at all. Reaching here means something built
	// this element's parent's children; if that parent IS the declared
	// reader, the document put the element exactly where the message
	// would send it, and the author's next step is to do nothing. The
	// fault is one layer up: the host's catalog says <reader> parses
	// this element while <reader>'s own Build hands its children to
	// BuildChildren, so the two halves of one registration contradict
	// each other. Both remedies below are real edits, and either fixes
	// it. Raised in review of #486.
	if e.parent == reader {
		return fmt.Errorf("markup: <%s> builds no component of its own, and it is already inside the <%s> that Context.Elements[%q].ParsedBy names — so the document is not the fault: <%s>'s Build hands its children to markup.BuildChildren instead of reading them. Either give <%s> a Build, or have <%s>'s Build read its <%s> children itself",
			e.Name, reader, e.Name, reader, e.Name, reader, e.Name)
	}
	return fmt.Errorf("markup: <%s> builds no component of its own — <%s> reads <%s> as data, so a <%s> is only valid where <%s> parses one",
		e.Name, reader, e.Name, e.Name, reader)
}

func buildComponent(e Element, ctx *Context) (gooey.Component, error) {
	// A host DECLARATION outranks a host builder, and a name in both is
	// refused rather than resolved. Two registrations for one element
	// means one of them is unreachable, and which one wins would depend
	// on the order these ifs happen to be written in — the same reason
	// registerElements panics on a duplicate builtin.
	// NIL IS NOT REGISTERED, the same answer Context.spec gives. A nil
	// *ElementDef declares nothing — no Build to call and no duplicate
	// to report — and reading d.Build off it is a nil dereference
	// INSIDE A LOAD. Measured before: Context{Elements: {"Leafy": nil}}
	// took the process down from here. Falling through leaves the
	// element unknown, which is what a key declaring nothing amounts
	// to, and the load fails by name. Raised in review of #486.
	if d, ok := ctx.Elements[e.Name]; ok && d != nil {
		if _, dup := ctx.Components[e.Name]; dup {
			return nil, fmt.Errorf("markup: <%s> is registered in both Context.Elements and Context.Components; one of them is unreachable, so declare it once", e.Name)
		}
		if d.Build == nil {
			return nil, noBuild(e, ctx)
		}
		w, err := d.Build(e, ctx)
		return named(e, ctx, w, err)
	}
	if b, ok := ctx.Components[e.Name]; ok {
		w, err := b(e, ctx)
		return named(e, ctx, w, err)
	}
	// The element registry (elements.go) is the vocabulary: each entry
	// carries what may be set on the element beside the code that reads
	// it. Naming is applied HERE, once, so no definition repeats it.
	if d, ok := elementDefs[e.Name]; ok {
		w, err := d.Build(e, ctx)
		return named(e, ctx, w, err)
	}
	// No definition and no registered builder: the Includes
	// convention is the last resort.
	if ctx.Includes != nil {
		file := strings.ToLower(e.Name) + ".gooey"
		if _, err := fs.Stat(ctx.Includes, file); err == nil {
			w, err := Include(ctx.Includes, file)(e, ctx)
			return named(e, ctx, w, err)
		}
	}
	return nil, fmt.Errorf("markup: unknown element <%s>", e.Name)
}

// buildMenuBar consumes its children as DATA rather than as components:
// <Menu> and <MenuItem> are declarations of the bar's contents, the way
// Grid track lists are, so they never enter the visual tree and never
// reach the general builder. Gesture attributes are validated through
// input.ParseGesture at load time — a hint that cannot parse is a typo
// you hear about at startup — and stored in the canonical spelling.
func buildMenuBar(e Element, ctx *Context) (gooey.Component, error) {
	style, err := BoundStyle(e, ctx)
	if err != nil {
		return nil, err
	}
	var menus []components.Menu
	for _, c := range e.Children {
		if c.Name != "Menu" {
			return nil, fmt.Errorf("markup: <MenuBar> children must be <Menu> elements, got <%s>", c.Name)
		}
		// THE ATTRIBUTE NAMES ARE CHECKED HERE BECAUSE NOTHING ELSE
		// WILL. checkAttrs runs inside build() (see the call above the
		// buildComponent switch), and these children never reach it —
		// this function reads them straight off e.Children, which is
		// what "consumed as DATA" means. So until this call existed,
		// <Menu Bogus="x"> and <MenuItem Frobnicate="yes"> LOADED
		// CLEAN: the loop below reads the names it knows and every
		// other attribute was accepted and silently dropped, which is
		// the exact defect the declared vocabulary exists to prevent.
		//
		// It works with no other change because both elements declare
		// Known: true, so ctx.spec finds an exhaustive Attrs set, and
		// Element.parent is already stamped at parse time. Neither
		// carries a Layout — both are Pseudo, which TakesLayout names as
		// a conjunct of its own — so the layout half of the universal set
		// is not offered on them. It said "a nil Proto makes TakesLayout
		// false" until round 10 of #486: a nil Proto now means only that
		// nobody can say, and Pseudo is the fact that answers.
		//
		// THAT WAS TRUE OF SEVEN UNIVERSALS AND FALSE OF THE EIGHTH.
		// Name is hoisted ABOVE the TakesLayout gate in both vocabulary
		// and AttrsFor, because addressability is not a layout
		// property — so <MenuItem Name="Save"> loaded clean while
		// nothing here ever called named(), and ctx.Named stayed empty.
		// Accepted, silently dropped: the exact class this declaration
		// exists to close. Found in review of #454.
		//
		// THE TWO GATES NO LONGER ASK THE SAME QUESTION, and this
		// sentence said they both ask !spec.Pseudo. Context.vocabulary
		// now decides Name on the CALL SITE — its `builds` parameter,
		// attrcheck.go — because a host's Context.Elements def may
		// carry ParsedBy and a real Build at once, and buildComponent
		// calls named() on what that Build returns. Grant.AttrsFor
		// still asks Pseudo, and catalog.go documents why the two
		// deliberately disagree;
		// TestTheDesignerOffersNoNameRowWhereTheLoaderHonoursOne pins
		// the divergence. This comment is two files from either of
		// them, so it was the one place a reader of buildMenuBar would
		// learn the opposite. Raised in review of #486 round 9.
		//
		// This is also what makes catalogen's half-check sound. Its
		// comment says the under-declared direction "stays loud the
		// ordinary way"; that sentence was false for exactly these two
		// elements until now, which left them the only elements in the
		// vocabulary with NEITHER direction guarded.
		if err := checkAttrs(c, ctx, true); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(c.Attrs["Title"])
		if title == "" {
			return nil, fmt.Errorf("markup: <Menu> needs a Title")
		}
		menu := components.Menu{Title: title}
		for _, ic := range c.Children {
			if ic.Name != "MenuItem" {
				return nil, fmt.Errorf("markup: <Menu> children must be <MenuItem> elements, got <%s>", ic.Name)
			}
			// Before the Separator short-circuit, so a typo on a
			// separator is reported rather than skipped past.
			if err := checkAttrs(ic, ctx, true); err != nil {
				return nil, err
			}
			// litBool, NOT == "true". The string compare is the idiom #470
			// removed in ten other places, and it is silent the same way
			// here: <MenuItem Separator="1"> and Separator="yes" loaded as
			// ORDINARY ITEMS, so a separator spelled the way half of Go
			// spells a bool became a menu entry with no text. The Text-less
			// form was loud only by accident, falling through to "needs
			// Text".
			//
			// TWO REVIEWS FOUND THIS INDEPENDENTLY AND THAT IS THE POINT.
			// Review of #454 reached it from the DECLARATION side: Separator
			// is declared KindBool by this branch — which is what puts the
			// row in the designer's property grid — and a declaration
			// checked against what the code reads is this branch's own
			// thesis. Review of #470 reached it from the SWEEP side, and
			// recorded a third unswept category beyond the two
			// bindsweep_test.go names: <Menu> and <MenuItem> are
			// ModeRestricted children with no AttrSpec at all, so Separator
			// is not a declaration that can be widened — it is a declaration
			// that does not exist. Neither route's guard could see the other
			// half, which is why the same line was written twice.
			//
			// litBool rather than the ParseBool spelling this branch first
			// used: #470 made it the one house grammar for a component
			// attribute, so optBool no longer exists to call.
			sep, err := litBool(ic, "Separator")
			if err != nil {
				return nil, err
			}
			if sep {
				// A SEPARATOR CARRIES NOTHING ELSE, and saying so is new.
				// This short-circuit used to run before every other
				// attribute was read, so `<MenuItem Separator="true"
				// Icon="assets/nope.png"/>` loaded clean — the same Icon
				// on a non-separator item is a load error naming the path
				// (TestAMissingIconAssetIsALoadError). One spelling of
				// the same markup kept the "everything resolvable fails
				// at load" posture and the other silently dropped it,
				// which reads as "my icon doesn't show up" with nothing
				// anywhere to explain it.
				//
				// Pre-existing for Text, Gesture, Checked and Command;
				// #455 is what added an attribute whose value is a FILE,
				// which is where a silent drop stops being cosmetic.
				// Reported in review of that PR. Every separator in this
				// repo is a bare <MenuItem Separator="true"/>, so
				// rejecting costs nothing and makes the trap loud.
				// ON A NON-EMPTY VALUE, not on presence. Every other read
				// in this builder treats an empty attribute as absent
				// (`if raw := strings.TrimSpace(ic.Attrs["Icon"]); raw !=
				// ""`), and gating on `_, ok :=` made `Icon=""` fatal here
				// and a no-op three lines down — one spelling meaning two
				// things. The error text is the tell: it promises the
				// attribute "would be accepted and silently ignored", and
				// for an empty value there is nothing to ignore, so the
				// diagnostic described a consequence that cannot happen.
				// Reported in review of #455.
				// DERIVED FROM THE DECLARATION, not enumerated. This
				// was a hand-written [...]string of exactly
				// defMenuItem.Attrs minus "Separator", in the same
				// package as defMenuItem — so the next attribute added
				// there would be silently accepted-and-ignored on a
				// separator, which is PRECISELY the defect this loop
				// exists to make loud. A guard whose staleness mode is
				// the bug it guards against is the one shape CLAUDE.md's
				// derive-never-enumerate rule is about.
				//
				// The declared order decides which attribute a
				// multi-attribute separator is reported for, and that is
				// stable because Attrs is a slice. Raised in review of
				// #455.
				for _, a := range defMenuItem.Attrs {
					if a.Name == "Separator" {
						continue
					}
					if v := strings.TrimSpace(ic.Attrs[a.Name]); v != "" {
						return nil, fmt.Errorf(
							"markup: <MenuItem Separator=%q %s=%q>: a separator is a rule "+
								"across the menu and carries nothing else — %s would be accepted "+
								"and silently ignored; drop it, or drop Separator",
							strings.TrimSpace(ic.Attrs["Separator"]), a.Name, v, a.Name)
					}
				}
				menu.Items = append(menu.Items, components.MenuItem{Separator: true})
				continue
			}
			it := components.MenuItem{Text: ic.Attrs["Text"]}
			// Text may name a binding, and it resolves to a STATIC string
			// at load. That is the whole contract, and the error below is
			// what keeps it from being a trap.
			//
			// The motivating case is a label the app has to compute and
			// the markup cannot know: "$EDITOR (nvim)" — the resolved
			// program rather than the variable's name. Without this there
			// is no way for an application to label a menu item at all.
			//
			// A PROPERTY HANDLE IS REFUSED rather than sampled.
			// MenuItem.Text is a plain string field read while painting,
			// so a handle resolved here would be read once, frozen, and
			// silently stop tracking — the bound label that never
			// updates. Refusing says so at load, where it can be fixed.
			if raw := ic.Attrs["Text"]; bindRe.MatchString(raw) {
				v, err := ctx.BindingValue(raw)
				if err != nil {
					return nil, fmt.Errorf("markup: <MenuItem Text=%q>: %w", raw, err)
				}
				s, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf(
						"markup: <MenuItem Text=%q> is %T; a menu item's Text is a static "+
							"string resolved at load, so it must bind a plain string — a "+
							"property handle would be sampled once and never update again",
						raw, v)
				}
				it.Text = s
			}
			if it.Text == "" {
				return nil, fmt.Errorf("markup: <MenuItem> needs Text (or Separator=\"true\")")
			}
			if g := ic.Attrs["Gesture"]; g != "" {
				ev, err := input.ParseGesture(g)
				if err != nil {
					return nil, fmt.Errorf("markup: <MenuItem Gesture=%q>: %w", g, err)
				}
				it.Gesture = ev.String()
			}
			// Checked makes the item a check item, and it BINDS: the
			// resolved handle is the same one the accelerator's
			// KeyBinding writes, so the check and the key are one state
			// rendered twice rather than two states kept in step. A
			// literal is refused — there is no such thing as a check
			// item whose box can never change.
			//
			// THROUGH Bound[bool], not through a bindRe pre-check that
			// says the same thing in its own words. The pre-check was
			// redundant — Bound refuses a non-binding on the next line —
			// and the words were the cost: #460's vocabulary-wide sweep
			// discriminates a real refusal from an incidental build
			// failure by the loader's own phrase ("is not a binding
			// expression") plus the attribute name, so this one
			// declaration refused correctly and still came back
			// UNVERIFIED. An attribute that opts out of the shared
			// wording opts out of the shared guard.
			if raw, ok := ic.Attrs["Checked"]; ok && raw != "" {
				if it.Checked, err = Bound[bool](ic, ctx, "Checked"); err != nil {
					// NO SECOND PREFIX. Bound already names the element and
					// the attribute, so re-wrapping with them printed
					// "markup: <MenuItem Checked=...>" twice. Only the
					// guidance is added, and it keeps the words two
					// different readers look for: the loader's own phrase,
					// which is what #460's sweep discriminates on, and
					// "bool handle", which TestALiteralCheckedIsALoadError
					// asks for because it is what an author has to write.
					return nil, fmt.Errorf("%w — Checked needs a bool handle "+
						"({{.Name}}); a literal check can never change", err)
				}
			}
			if err := menuItemIcon(ic, ctx, &it); err != nil {
				return nil, err
			}
			cmd, err := ctx.InvokeCommand(ic.Attrs["Command"])
			if err != nil {
				return nil, fmt.Errorf("markup: <MenuItem Command=%q>: %w", ic.Attrs["Command"], err)
			}
			it.Action = cmd
			menu.Items = append(menu.Items, it)
		}
		menus = append(menus, menu)
	}
	return &components.MenuBar{Menus: menus, Style: style}, nil
}

// menuItemIcon reads the two icon attributes onto the item.
//
// THEY ARE TWO ATTRIBUTES BECAUSE THE TWO TIERS DRAW DIFFERENT THINGS,
// which is the whole finding behind #400 and the reason this is not
// modelled as one Src with a fallback. Everywhere else in the framework
// the cell-plane tier is graphics.DrawHalfblock over the same image; a
// dropdown row is ONE CELL TALL, so that is two vertical samples for the
// entire glyph, and the issue measured two clearly different icons
// coming back as the same uniform '▀'. There is no rendering of Icon
// that works here, so the second tier is a rune the author chooses.
//
// Icon is LITERAL ONLY, where <Image Src> takes either form. Not an
// omission and not a smaller feature: components.Image.Src is a
// *prop.Property[image.Image] and tracks its source, MenuItem.Icon is a
// plain field read while painting. A handle resolved here would be
// sampled once and silently freeze — the same trap Text spells out two
// screens up, refused for the same reason and in the same place.
func menuItemIcon(ic Element, ctx *Context, it *components.MenuItem) error {
	if raw := strings.TrimSpace(ic.Attrs["Icon"]); raw != "" {
		if bindRe.MatchString(raw) {
			return fmt.Errorf(
				"markup: <MenuItem Text=%q Icon=%q>: Icon takes a file path, not a binding — "+
					"a menu item's icon is a plain field read while painting, so a bound handle "+
					"would be sampled once at load and never update again",
				it.Text, raw)
		}
		fsys := ctx.assets()
		if fsys == nil {
			return fmt.Errorf("markup: <MenuItem Icon=%q>: no file system to load from — this tree was built from bytes; use markup.Load or set Context.Includes", raw)
		}
		img, err := imaging.Load(fsys, raw)
		if err != nil {
			return fmt.Errorf("markup: <MenuItem Icon=%q>: %w", raw, err)
		}
		it.Icon = img
	}
	// IconRune is ONE rune, counted in runes and not bytes, because the
	// question here is how many glyphs — the gutter's three CELLS are
	// components.Menu's arithmetic, and an emoji is one glyph in two of
	// them. Refusing a second glyph at load beats clipping it to a half
	// a glyph at paint, which is not drawable.
	if raw := strings.TrimSpace(ic.Attrs["IconRune"]); raw != "" {
		// THE SAME REFUSAL Icon gets, and for the same reason — the field
		// is read while painting, so a bound handle freezes at load.
		//
		// Without it a binding fell through to the glyph count below and
		// was refused by a message describing a DIFFERENT MISTAKE: the
		// author tried to bind, and `IconRune="{{.Glyph}}"` came back
		// "IconRune is one glyph … and 10 were given". Nothing in
		// checkAttrs enforces BindsLiteral — it validates attribute NAMES
		// — so this function is the only place the declared Binds is
		// enforced at all, and for IconRune it was being enforced by
		// accident. Found in review of #455.
		if bindRe.MatchString(raw) {
			return fmt.Errorf(
				"markup: <MenuItem Text=%q IconRune=%q>: IconRune takes one literal glyph, not a "+
					"binding — a menu item's icon rune is a plain field read while painting, so a "+
					"bound handle would be sampled once at load and never update again",
				it.Text, raw)
		}
		rs := []rune(raw)
		if len(rs) != 1 {
			return fmt.Errorf(
				"markup: <MenuItem Text=%q IconRune=%q>: IconRune is one glyph — the icon gutter "+
					"holds exactly one, and %d were given",
				it.Text, raw, len(rs))
		}
		// AND IT HAS TO OCCUPY A CELL. One rune is not one column: a
		// combining mark survives TrimSpace, passes the count above, and
		// measures ZERO — while Buffer.SetString still consumes a cell
		// for it. The gutter then measures three columns and paints
		// four, so every label sits right of where popupRect sized for
		// it, the row overruns its own width and loses its right border
		// to the clip, and the mnemonic rule — placed at
		// StringWidth(lead) — lands a cell left of the accelerator.
		//
		// Refusing at load rather than coping at paint, for the reason
		// the count check beside it exists: a glyph that cannot be drawn
		// is an author mistake, and this is the last place anyone can
		// still be told about it. Found in review of #455.
		//
		// A control is refused by name, because the width no longer finds
		// it: a cell draws one as a one-column placeholder (#672).
		if render.IsControl(rs[0]) {
			return fmt.Errorf(
				"markup: <MenuItem Text=%q IconRune=%q>: IconRune must be a glyph — %U is a "+
					"control character, which a cell draws only as a placeholder",
				it.Text, raw, rs[0])
		}
		if render.StringWidth(string(rs[0])) < 1 {
			return fmt.Errorf(
				"markup: <MenuItem Text=%q IconRune=%q>: IconRune must be a glyph that occupies "+
					"a cell — %q is one rune but measures zero columns, so it would consume a "+
					"cell the gutter did not reserve and shift every label in the dropdown",
				it.Text, raw, raw)
		}
		it.IconRune = rs[0]
	}
	// THE PIXEL TIER NEEDS ITS CELL-TIER PARTNER, and this is last so the
	// two refusals above keep their own messages: a missing asset and a
	// bound Icon each describe a different mistake and must not be
	// reported as this one.
	//
	// The gutter is reserved unconditionally — three cells the moment any
	// item carries either field, protocol or no protocol — and the spec
	// is right that it must be, because the capability probe answers
	// after the first frame and a conditional reservation would visibly
	// reflow the dropdown. What that leaves uncovered is an item carrying
	// ONLY an Icon on a terminal that never gets a protocol: iconGutter
	// falls through to spaces(w), so those three columns stay blank for
	// the life of the program, not for one frame, and nothing anywhere
	// says why. That is the separator case's shape exactly — markup
	// accepted, then silently drawing nothing — and it gets the separator
	// case's answer.
	//
	// This does NOT make IconRune a fallback. The spec is explicit that
	// neither field degrades to the other and that the tiers draw
	// different things; requiring both is what authoring two tiers means,
	// and it is resolvable at load, where this repo answers every
	// question it can. Reported in review of #455.
	if it.Icon != nil && it.IconRune == 0 {
		return fmt.Errorf(
			"markup: <MenuItem Text=%q Icon=%q>: an Icon needs an IconRune beside it — the icon "+
				"gutter is reserved whether or not the terminal has a graphics protocol, and "+
				"without a rune this item draws three blank columns on every terminal that "+
				"has none",
			it.Text, strings.TrimSpace(ic.Attrs["Icon"]))
	}
	return nil
}

func named(e Element, ctx *Context, w gooey.Component, err ...error) (gooey.Component, error) {
	if len(err) > 0 && err[0] != nil {
		return nil, err[0]
	}
	if n := e.Attrs["Name"]; n != "" {
		ctx.Named[n] = w
	}
	return w, nil
}

var bindRe = regexp.MustCompile(`\{\{\s*\.([A-Za-z0-9_.]+)\s*\}\}`)

// IsBinding reports whether s holds a {{.Path}} binding. It is the test
// the builders use to read an attribute as a binding rather than a
// literal: buildImage reads a Src that fails it as a file path, and
// Command resolves a value that fails it (and is no handler expression)
// against Context.Handlers.
func IsBinding(s string) bool { return bindRe.MatchString(s) }

// wholeBindRe is bindRe anchored to the whole value: an attribute that
// IS one {{.Path}} binding, not one that contains one.
var wholeBindRe = regexp.MustCompile(`^\s*\{\{\s*\.[A-Za-z0-9_.]+\s*\}\}\s*$`)

// textBindableTypes names, for the load error, every type a {{.Path}}
// in text position can render. It is prose, so it can drift from the
// switch in textSource — TestTextBindableTypesListMatchesTheSwitch
// binds a handle of every name in it and refuses every type absent
// from it, which is what keeps the two honest.
const textBindableTypes = "string, int, int64, float64, bool, time.Duration, render.Color"

// hexDigits backs colorText. Hand-rolled rather than fmt.Sprintf
// because this runs on every evaluation of a text computed, i.e. inside
// the repaint path.
const hexDigits = "0123456789abcdef"

// colorText renders a color the way the rest of the repo already
// writes one: "#rrggbb", "#aarrggbb" for one with an alpha, and the
// EMPTY STRING for an unset color.
//
// Both halves are borrowed, not invented. "#rrggbb" is the only color
// literal gooey's markup accepts (paint.ParseColor documents it as
// exactly that, kept identical so a Stroke and a Style are written the
// same way), so a color that is displayed can be pasted back into an
// attribute. The empty string for Set==false is the control plane's
// own answer (mcp's hexColor), which matters because a theme editor
// can read the same color through markup and through the MCP surface
// and must not see two different renderings of "no color".
func colorText(c render.Color) string {
	if !c.Set {
		return ""
	}
	b := make([]byte, 0, 9)
	b = append(b, '#')
	if a := c.Alpha(); a != 0xff {
		b = append(b, hexDigits[a>>4], hexDigits[a&0xf])
	}
	b = append(b,
		hexDigits[c.R>>4], hexDigits[c.R&0xf],
		hexDigits[c.G>>4], hexDigits[c.G&0xf],
		hexDigits[c.B>>4], hexDigits[c.B&0xf])
	return string(b)
}

// textSource turns one resolved binding value into a string producer,
// or reports that its type has no text rendering.
//
// THE RETURNED CLOSURE MUST ONLY BE CALLED FROM INSIDE AN EVALUATING
// COMPUTED. That is the whole mechanism: the handle's Get lives in the
// closure body rather than here, so it runs with the text computed on
// prop's evalStack and records a dependency (prop/prop.go recordRead).
// Converting eagerly — reading h.Get() at build time and closing over
// the string — compiles, loads, paints the right characters once, and
// then the label never updates again. Nothing in the framework catches
// that; only a damage-count assertion does.
//
// The formats are deliberately the CANONICAL form of each type, not a
// display policy:
//
//   - int/int64: base 10. There is no other candidate.
//   - float64: strconv 'f' with -1 precision — the shortest decimal
//     that parses back to the same float64. Lossless, and 'f' never
//     switches to an exponent, so a plain 1234567.5 does not surface
//     as "1.2345675e+06" the way %v would. It does mean 1.0/3 renders
//     all seventeen digits; a label that wants two decimals wants a
//     converter, not a different default here.
//   - bool: "true"/"false", the Go form. "Yes"/"No" and "on"/"off" are
//     display policy and, worse, a localization question.
//   - time.Duration: the type's own String — "1h32m0s", "320ms" —
//     which round-trips through time.ParseDuration. format.DurationShort
//     renders the prettier "1h32m", and being prettier is exactly why
//     it is a choice the author makes rather than one baked in here.
//   - render.Color: see colorText.
//
// Anything more opinionated belongs to the converter-stage grammar the
// format package is already written for ({{.Size | bytes}}, #99) or to
// a format constructor in the viewmodel. This switch exists to delete
// the strconv adapter that every numeric label needs today, not to
// become a formatting language.
func textSource(v any) (func() string, bool) {
	switch h := v.(type) {
	case *prop.Property[string]:
		return h.Get, true
	case *prop.Property[int]:
		return func() string { return strconv.Itoa(h.Get()) }, true
	case *prop.Property[int64]:
		return func() string { return strconv.FormatInt(h.Get(), 10) }, true
	case *prop.Property[float64]:
		return func() string { return strconv.FormatFloat(h.Get(), 'f', -1, 64) }, true
	case *prop.Property[bool]:
		return func() string { return strconv.FormatBool(h.Get()) }, true
	case *prop.Property[time.Duration]:
		return func() string { return h.Get().String() }, true
	case *prop.Property[render.Color]:
		return func() string { return colorText(h.Get()) }, true

	// The same vocabulary as plain values. A context may hold a
	// constant instead of a handle, and it would be a wart for a
	// string constant to render while an int constant is a load error.
	case string:
		return func() string { return h }, true
	case int:
		s := strconv.Itoa(h)
		return func() string { return s }, true
	case int64:
		s := strconv.FormatInt(h, 10)
		return func() string { return s }, true
	case float64:
		s := strconv.FormatFloat(h, 'f', -1, 64)
		return func() string { return s }, true
	case bool:
		s := strconv.FormatBool(h)
		return func() string { return s }, true
	case time.Duration:
		s := h.String()
		return func() string { return s }, true
	case render.Color:
		s := colorText(h)
		return func() string { return s }, true
	}
	return nil, false
}

// TextOf is v, a plain value, as {{.Path}} in a Text shows it, for a
// provider that turns a typed result into text. It reports false for a
// type a Text cannot show.
func TextOf(v any) (string, bool) {
	read, ok := textSource(v)
	if !ok {
		return "", false
	}
	return read(), true
}

// bindText turns content with {{.Path}} bindings and {{ns:Func …}}
// value-namespace calls into a computed string property. Pure-literal
// content returns (nil, nil). Resolution happens once at build time —
// handles, not values — so evaluation does no lookups; this is the
// "lvalue semantics" of the design.
//
// The computed reads every part's handle on each evaluation, so a
// change to any of them repaints exactly the components that display
// this text — including the handle a value provider built, whose own
// argument Gets are subscriptions for the same reason.
//
// A bound path need not be a string. textSource converts the scalar
// types listed in textBindableTypes, so <Text>count: {{.N}}</Text> over
// a *prop.Property[int] is ordinary markup; the conversion is a closure
// called from inside this computed, so it subscribes exactly as a
// string handle does.
//
// Content that contains a brace expression this package cannot resolve
// is a LOAD ERROR, not literal text; see scan.go for why.
func bindText(content string, ctx *Context) (*prop.Property[string], error) {
	segs, err := scanBindings(content)
	if err != nil {
		return nil, err
	}
	type part struct {
		lit string
		get func() string // nil for a literal segment
	}
	var parts []part
	dynamic := false
	for _, sg := range segs {
		switch sg.kind {
		case segLiteral:
			parts = append(parts, part{lit: sg.text})
		case segPath:
			dynamic = true
			v, err := resolve(ctx.Values, sg.text)
			if err != nil {
				return nil, err
			}
			get, ok := textSource(v)
			if !ok {
				return nil, fmt.Errorf("markup: {{.%s}} is %T; text renders %s — as a *prop.Property[T] handle or a plain value", sg.text, v, textBindableTypes)
			}
			parts = append(parts, part{get: get})
		case segCall:
			dynamic = true
			h, err := ctx.valueHandle(sg.call)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part{get: h.Get})
		}
	}
	if !dynamic {
		return nil, nil
	}
	return prop.NewComputed(func() string {
		var sb strings.Builder
		for _, p := range parts {
			if p.get != nil {
				sb.WriteString(p.get())
			} else {
				sb.WriteString(p.lit)
			}
		}
		return sb.String()
	}), nil
}

// styleNamed resolves a style NAME against ctx.Styles and fails on one
// that was never registered.
//
// Every one of the six style lookups used to be a bare map index, so a
// missing name yielded the zero Style and the page loaded clean and
// painted unstyled. `Style="dmi"` for `dim` was not an error, it was
// plain text — and the symptom reads as somebody's deliberate choice
// rather than a typo. Two independent readers of this repo hit it on the
// same afternoon; one A/B'd it, loading a page with `Style="accentt"`
// successfully while a mistyped BINDING in the same file failed the load
// instantly.
//
// That inconsistency is the bug. The rule is that everything resolvable
// resolves at load — checkAttrs already rejects an unknown attribute
// NAME, so rejecting an unknown style VALUE is the same promise applied
// one level down.
//
// The style tokens (gooey.StyleWarn and the others) are the names nobody
// has to register: they mean the same on every page, and a host or a page
// that names one gives it its own look.
//
// An EMPTY attribute stays valid and means the zero style. Absent and
// empty are "no style"; only a name that was typed and does not exist is
// an error.
func styleNamed(e Element, ctx *Context, attr, name string) (render.Style, error) {
	if name == "" {
		return render.Style{}, nil
	}
	st, ok := ctx.Styles[name]
	if !ok {
		st, ok = components.TokenStyle(name)
	}
	if !ok {
		return render.Style{}, fmt.Errorf("markup: <%s %s=%q>: no style named %q is registered", e.Name, attr, name, name)
	}
	return st, nil
}

// UnresolvedError is a binding path the context does not contain. It is
// typed, rather than the plain fmt.Errorf it used to be, so a caller can
// tell "this document names something that is not here" apart from every
// other load failure WITHOUT matching on message text.
//
// The caller that needs it is the control plane: an endpoint scoped to
// an island builds markup against a PRUNED value surface, and has to
// report a document that reached past the grant differently from a
// document with a typo. errors.As plus one map lookup answers that; the
// alternative it replaced was building the document a second time
// against the full surface to see whether it would have worked, which
// runs every load-time side effect in the document twice.
type UnresolvedError struct{ Path string }

func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("markup: %q not found in context", e.Path)
}

func resolve(values map[string]any, path string) (any, error) {
	segs := strings.Split(path, ".")
	var cur any = values
	for _, s := range segs {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("markup: cannot resolve %q past %T", path, cur)
		}
		cur, ok = m[s]
		if !ok {
			return nil, &UnresolvedError{Path: path}
		}
	}
	return cur, nil
}
