package markup

import (
	"errors"
	"fmt"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/prop"
)

// errTemplateTooDeep is the depth refusal's identity, so the enclosing
// templates it passes through can tell it from an ordinary row failure
// and leave it alone. See MaxTemplateDepth.
var errTemplateTooDeep = errors.New("markup: <ItemsView.ItemTemplate>: nested item templates too deep")

// buildItemsView is the markup side of DataTemplates, and the one place
// where a template becomes a factory:
//
//	<ItemsView Items="{{.Stories}}" Selected="{{.Sel}}" Activate="{{.Open}}">
//	  <ItemsView.ItemTemplate>
//	    <HStack Gap="1">
//	      <Text>{{.Title}}</Text>
//	      <Text Style="dim">{{.Published}}</Text>
//	    </HStack>
//	  </ItemsView.ItemTemplate>
//	</ItemsView>
//
// The template's Element subtree is CAPTURED, not built. Each item gets
// its own instance, built against its own Context whose Values are that
// item's handles — UserControl isolation, applied per row: inside the
// template, dot is the ITEM, and the page's own values are deliberately
// out of reach. A row cannot accidentally bind the page's selected index
// where it meant the item's; it has no name for it.
//
// Everything else the document carries — styles, registered components,
// code-behind handlers, includes, the dispatcher, the xmlns table — is
// inherited, so a template may place a registered component exactly like
// any other markup. That is what lets a migrated control keep its custom
// cell (finder's match highlighting) while the template does the placing.
func buildItemsView(e Element, ctx *Context) (gooey.Component, error) {
	items, err := boundItems(e, ctx)
	if err != nil {
		return nil, err
	}
	tmpl, ok := e.Props["ItemTemplate"]
	if !ok {
		return nil, fmt.Errorf("markup: <ItemsView> needs an <ItemsView.ItemTemplate>")
	}
	if len(tmpl.Children) != 1 {
		return nil, fmt.Errorf("markup: <ItemsView.ItemTemplate> needs exactly one child element, got %d", len(tmpl.Children))
	}
	row := tmpl.Children[0]

	kids, attach, err := buildChildren(e, ctx)
	if err != nil {
		return nil, err
	}
	if len(kids) > 0 {
		return nil, fmt.Errorf("markup: <ItemsView> takes no visual children; its rows come from <ItemsView.ItemTemplate>")
	}

	factory := templateFactory(row, ctx)
	surfaces := map[gooey.Component]*rowSurfaces{}

	key, err := litString(e, "Key")
	if err != nil {
		return nil, err
	}
	v := &components.ItemsView{
		Items: items,
		Key:   key,
		Template: func(values map[string]any) (gooey.Component, error) {
			s := newRowSurfaces(ctx)
			w, err := factory(values, nil, s)
			if err != nil {
				s.retire()
				return nil, err
			}
			surfaces[w] = s
			return w, nil
		},
		Retired: func(w gooey.Component) {
			if s, ok := surfaces[w]; ok {
				delete(surfaces, w)
				s.retire()
			}
		},
		// The house highlight steps aside for a template that names the
		// reserved value: mentioning _selected is how a template says it
		// is drawing selection itself.
		Highlight: !mentions(row, components.SelectedKey),
	}
	if suppliedAttr(e, "Selected") {
		if v.Selected, err = Bound[int](e, ctx, "Selected"); err != nil {
			return nil, err
		}
	}
	if v.Activate, err = ctx.InvokeCommand(e.Attrs["Activate"]); err != nil {
		return nil, fmt.Errorf("markup: <ItemsView Activate=%q>: %w", e.Attrs["Activate"], err)
	}
	if v.SelectionChanged, err = ctx.Command(e.Attrs["SelectionChanged"]); err != nil {
		return nil, fmt.Errorf("markup: <ItemsView SelectionChanged=%q>: %w", e.Attrs["SelectionChanged"], err)
	}
	// Focusable is XAML's spelling; the Go field is the zero-defaulted
	// inverse. Only the two boolean words are accepted — a typo here
	// would otherwise silently leave the view in the tab order.
	//
	// Through litBool since review of #470, which is the same two words
	// and one more agreement: this accepted Focusable="" as true while
	// every other literal bool in the vocabulary now refuses an empty
	// value. It was written before that helper existed, and the hand-rolled
	// switch is exactly how one attribute comes to answer differently from
	// its siblings.
	focusable, err := litBool(e, "Focusable")
	if err != nil {
		return nil, err
	}
	if _, ok := e.Attrs["Focusable"]; ok {
		v.NoFocus = !focusable
	}
	if err := attachAll(e, v, attach); err != nil {
		return nil, err
	}
	// One throwaway row against the first item, so a template binding
	// that does not resolve fails the LOAD like every other binding here.
	// An empty collection has nothing to check against; those errors
	// surface at first realization and are painted into the view.
	if err := v.Validate(); err != nil {
		// ALREADY ATTRIBUTED, and unwrapped once rather than sixty-four
		// times. The depth refusal is raised at the INNERMOST seam and
		// passes back out through every enclosing template, so wrapping
		// it here put "markup: <ItemsView.ItemTemplate>: " in front of
		// it once per level — a message whose first usable word is 2KB
		// in. attributedErr does the same job for the control path,
		// which is why "control node.gooey" appears once. Raised in
		// review of #490.
		if errors.Is(err, errTemplateTooDeep) {
			return nil, err
		}
		return nil, fmt.Errorf("markup: <ItemsView.ItemTemplate>: %w", err)
	}
	return v, nil
}

// rowSurfaces is what one template row put in the page's Declared map, so
// that the end of the row takes it out again.
type rowSurfaces struct {
	home *Context // whose Declared map; see Context.declHome
	keys []gooey.Component
	// outer is the row this one's list is in, and inner the rows of the
	// lists in this one. A row takes its inner rows with it, because a
	// list that leaves the tree does not retire its own.
	outer *rowSurfaces
	inner map[*rowSurfaces]bool
	gone  bool
}

// newRowSurfaces is for a row of a list built in ctx.
func newRowSurfaces(ctx *Context) *rowSurfaces {
	s := &rowSurfaces{home: ctx.declaredHome(), outer: ctx.declRow}
	if s.outer == nil {
		return s
	}
	if s.outer.gone {
		// The list is in an instance that is no row, or no longer one.
		s.gone = true
		return s
	}
	if s.outer.inner == nil {
		s.outer.inner = map[*rowSurfaces]bool{}
	}
	s.outer.inner[s] = true
	return s
}

func (s *rowSurfaces) register(built map[gooey.Component]DeclaredSurface) {
	if s.gone || len(built) == 0 {
		return
	}
	if s.home.Declared == nil {
		s.home.Declared = map[gooey.Component]DeclaredSurface{}
	}
	for w, ds := range built {
		s.home.Declared[w] = ds
		s.keys = append(s.keys, w)
	}
}

func (s *rowSurfaces) retire() {
	if s.gone {
		return
	}
	s.gone = true
	for _, w := range s.keys {
		delete(s.home.Declared, w)
	}
	s.keys = nil
	for in := range s.inner {
		in.retire()
	}
	if s.outer != nil {
		delete(s.outer.inner, s)
	}
}

// declaredHome is the Context whose Declared map a row built under ctx
// registers in.
func (ctx *Context) declaredHome() *Context {
	if ctx.declHome != nil {
		return ctx.declHome
	}
	return ctx
}

// mentions reports whether name appears anywhere in an element subtree —
// in an attribute value, in text content, or in a property element. It is
// a textual test on purpose: the question is whether the template AUTHOR
// referred to a reserved value, and at this point the bindings inside it
// have not been resolved against anything.
func mentions(e Element, name string) bool {
	if strings.Contains(e.Text, name) {
		return true
	}
	for _, v := range e.Attrs {
		if strings.Contains(v, name) {
			return true
		}
	}
	for _, p := range e.Props {
		if mentions(p, name) {
			return true
		}
	}
	for _, c := range e.Children {
		if mentions(c, name) {
			return true
		}
	}
	return false
}

// boundItems is <ItemsView Items>: an item source, or a page's own
// `records` property, whose rows are its records.
func boundItems(e Element, ctx *Context) (*prop.Property[components.ItemSource], error) {
	if v, err := ctx.BindingValue(e.Attrs["Items"]); err == nil {
		if rows, ok := v.(*prop.Property[[]map[string]any]); ok {
			return components.RecordsSource(rows), nil
		}
	}
	return Bound[components.ItemSource](e, ctx, "Items")
}

// templateFactory captures a template's single child and returns the
// function that builds one instance of it per call, against a Context
// whose Values are the instance's own: the item for an
// <ItemsView.ItemTemplate> row, the toast for a <ToastHost.ToastTemplate>.
// It is buildItemsView's row machinery, lifted out unchanged so a toast
// template gets the same partition — rowPartition in
// boundaryfields_test.go — rather than a second one.
//
// wrap is the command wrapper the instance's Context carries
// (Context.wrapCommand); nil inherits the one ctx had when the template
// was captured.
//
// s is where a row's declared surfaces go, for whoever builds the instance
// to retire. A toast passes nil: nothing says when a toast is gone, so its
// surfaces stay in its own Context.
func templateFactory(row Element, ctx *Context) func(values map[string]any, wrap func(gooey.Action) gooey.Action, s *rowSurfaces) (gooey.Component, error) {
	// The namespace table is captured HERE, at build time, for the same
	// reason Build saves and restores it: a row is instantiated long
	// after this document finished loading, and a handler expression
	// inside the template must still resolve against the prefixes THIS
	// document declared.
	ns := ctx.ns
	// The resource scope is captured beside it, for the same reason and
	// with a sharper failure if it is not: a row is realized long after
	// the scope that declared its styles was popped, so a template naming
	// a page-declared <Style> would resolve against an empty chain at
	// SCROLL time.
	//
	// Half-hidden, which is why it is worth stating. Validate builds one
	// throwaway row at load, so a collection that is non-empty then does
	// catch the error at load — but a table fed by a timer is empty at
	// load, and the same typo surfaces on first scroll instead.
	res := ctx.res
	// The PAGE's armed set, captured here for the same reason as the two
	// above: a row is realized long after this build finished, and
	// document.build restores ctx.arms.sinks to the outer map when it
	// returns — so reading it inside the factory would consult whatever
	// scope happens to be current then, not the page whose arms matter.
	// Raised in review of #459.
	//
	// arms.outer FIRST, and the name is the reason. ctx.arms.sinks is the
	// page's map only when this <ItemsView> is built at page level; for a
	// list declared INSIDE another list's item template it is the outer
	// row's deliberately row-local map, so the inner rows got an
	// arms.outer pointing at a row and the page's arms were invisible to
	// them. Load time was still covered by collide; scroll time was not,
	// and an inner row then erased a live page failure with no refusal
	// anywhere. arms.outer is the page's map at every depth, because a
	// row context copies it through unchanged.
	//
	// The outer ROW's own arms are not lost by this: they go on the
	// document's nested record, where a second arm on the same sink is
	// now a load error in its own right. Raised in review of #459.
	pageArmed := ctx.arms.outer
	if pageArmed == nil {
		pageArmed = ctx.arms.sinks
	}
	pageNested := ctx.arms.nested
	// AND THE PAGE'S PENDING-ARM CARRIER, captured here rather than read
	// inside the factory. It is not what the row ARMS through — the row
	// builds its own, below — it is how the row answers "am I the
	// load-time probe": open means ItemsView.Validate is realizing its
	// throwaway row inside the page build, closed means the composer is
	// realizing a real one after Build returned. Read per row instead of
	// captured, ctx.arms.pending would be nil at scroll time, which is
	// the same answer by accident rather than by rule, and it would make
	// the reply depend on what a caller left on the page's Context.
	// Raised in review of #459.
	pagePending := ctx.arms.pending
	// AND THE DOCUMENT'S FS, captured here for the same reason as every
	// other local above — read inside the factory it is nil for every
	// row that matters. (This sentence named three of them and dropped
	// two, and a later comment counted from it and inherited the
	// undercount. Raised in review of #543.)
	//
	// Load installs ctx.fsys and RESTORES IT IN A DEFER, so the only
	// factory call that sees it is ItemsView.Validate's
	// load-time throwaway probe row; the composer realizes every real row
	// after Load returned. Measured with a probe builder recording
	// c.fsys != nil per realization, with `fsys: ctx.fsys` read inside
	// the closure:
	//
	//	after Load:            [true]
	//	after composing rows:  [true false false false]
	//
	// So the first round of this fix repaired the one realization nobody
	// scrolls and left <Image Src="logo.png"> failing on every row a user
	// sees. Raised in review of #490, against the previous round's own
	// answer — and the test that was supposed to pin it could not, for
	// exactly the same reason: it asserted only that Load succeeded, and
	// the <Image> it exercised was built by the probe row.
	docFS := ctx.fsys
	// AND THE DEPTH BOUND, under the same build-time-capture rule as
	// every local above it rather than as an exception to it. (Stated
	// as the rule and not as a count: the sentence here said "its four
	// neighbours above" and there were six, an undercount inherited
	// from docFS's own comment, which named three and dropped two —
	// and which now states the rule too. Raised in review of #543.) It
	// is read correctly today — nothing assigns into an existing
	// Context's rowDepth, and control() writes only to the child it is
	// about to build — but that is a property of code in another file,
	// not of this seam, and this package does mutate a parent Context
	// in place elsewhere (usercontrol.go, `parent.Declared`). The value
	// being read late is the one standing between a self-supplying item
	// source and `fatal error: stack overflow`, which takes the process
	// down without running Screen.Restore and leaves the terminal in
	// raw mode. A local costs nothing. Raised in review of #490.
	rowDepth := ctx.rowDepth
	// AND THE TOAST'S COMMAND WRAPPER, captured like the rest. A row of
	// a list inside a <ToastHost.ToastTemplate> is still inside the
	// toast, so its commands dismiss the toast too; see
	// Context.wrapCommand.
	outerWrap := ctx.wrapCommand
	return func(values map[string]any, wrap func(gooey.Action) gooey.Action, s *rowSurfaces) (gooey.Component, error) {
		if wrap == nil {
			wrap = outerWrap
		}
		// THE ROW SEAM IS COUNTED, not judged by identity. See
		// MaxTemplateDepth for why a recursive template is a legitimate
		// shape and the control cycle check is the wrong instrument for
		// it. Refused HERE rather than inside the row build so the
		// message names the seam the author has to look at.
		if rowDepth >= MaxTemplateDepth {
			return nil, fmt.Errorf("%w: reached %d levels — a template that instantiates its own control terminates only when the item source does, and this one has not. Check that the projection stops supplying children at the leaves",
				errTemplateTooDeep, MaxTemplateDepth)
		}
		rowPending := &deferredArms{open: true}
		item := &Context{
			Values:     values,
			Styles:     ctx.Styles,
			Components: ctx.Components,
			Handlers:   ctx.Handlers,
			Includes:   ctx.Includes,
			Dispatcher: ctx.Dispatcher,
			Named:      map[string]gooey.Component{},
			// A ROW IS NOT A BOUNDARY, and this literal used to behave
			// like one. It copied ten fields and dropped six, so a row
			// was a control boundary nobody had declared — with a
			// different partition from the one control() enforces and no
			// statement of it anywhere.
			//
			// The six below are the drop, and two of them cost more than
			// a missing convenience:
			//
			// Elements is the DECLARED element vocabulary. Without it
			// <Meter Level="{{.N}}"/> inside an <ItemsView.ItemTemplate>
			// failed with "unknown element <Meter>" while the same Meter
			// registered under the undeclared Components spelling worked
			// — the incentive backwards, which is the whole defect #314
			// is about, reproduced one seam over from the one it fixed.
			//
			// controls is the load-time cycle ancestry, and dropping it
			// RESET it. A control whose template instantiates the same
			// control, fed an item source that supplies itself, reached
			// indexOf(parent.controls, name) with an empty slice and
			// recursed until `fatal error: stack overflow` — which is
			// exactly the #216 crash that check exists to turn into a
			// load error, and a fatal skips Screen.Restore.
			//
			// Rules, Dir and Variant are the same class with smaller
			// symptoms: a validation rule, a resource directory and a
			// theme variant, all resolvable on the page and silently
			// absent in a row of it.
			//
			// WHAT STAYS ROW-SCOPED, each because a reason says so and
			// not because nobody looked — rowPartition in
			// boundaryfields_test.go is the derived form of this list and
			// fails on a field Context grows:
			//
			//   - Named. A row's names are its own; uniqueness is per
			//     document and a scrolling list would collide with
			//     itself.
			//   - arms. Constructed member by member below, four members
			//     diverging for four different reasons.
			//   - declared. The dependency properties of the control
			//     being instantiated, installed for the duration of ONE
			//     runSetup call. A row is not that call, and runSetup's
			//     save/restore exists precisely so a nested instantiation
			//     cannot see the wrong declarations.
			//   - Declared. The row builds into a map of its own, and
			//     rowSurfaces copies it to the page's when the row is
			//     built and takes it out when the row retires. Sharing the
			//     page's map here would leave nothing to say which entries
			//     are the row's, or that a failed row has none.
			//
			// Raised in review of #490, twice — the second time against
			// the first time's answer.
			Elements:       ctx.Elements,
			Rules:          ctx.Rules,
			Providers:      ctx.Providers,
			ValueProviders: ctx.ValueProviders,
			Sealed:         ctx.Sealed,
			Dir:            ctx.Dir,
			Variant:        ctx.Variant,
			// THE ROW'S ARM SCOPE, CONSTRUCTED rather than inherited,
			// and this is the only place in the package that does not
			// simply copy the parent's. Every member diverges from what
			// `child.arms = parent.arms` would give it, for a different
			// reason, and building it in one literal is what makes the
			// four reasons readable as a set.
			arms: armScope{
				// ROW-SCOPED, and not merely non-nil. This is the only
				// *Context in the package built outside document.build,
				// so it is the one place the sinks map arrives nil — and
				// elements.go WRITES to it, which panicked with
				// "assignment to entry in nil map" for a <Frozen
				// AllowError> in a template. A panic inside Build is the
				// exact defect the Settable() guard was added to remove,
				// and the timing here is worse: Validate realizes one
				// throwaway row at load, so a collection that is
				// non-empty then panics during Build, while a table fed
				// by a timer is empty at load and the same markup panics
				// on FIRST SCROLL — inside the composer, where a panic
				// skips Screen.Restore.
				//
				// Sharing the PAGE's map would be the wrong scope rather
				// than the expensive one: this factory runs per row
				// realization and never unregisters, so a scrolling list
				// would accumulate an entry per row and then refuse its
				// own second row. A fresh map per row keeps the guard
				// meaningful WITHIN a row — two <Frozen> in one template
				// sharing a sink still collide, which is the real
				// page-shape — and lets each row arm the same template
				// sink, whose handle a projection normally makes per-row.
				//
				// NORMALLY, and the qualifier is the residual hole:
				// nothing here enforces it. components/itemsview.go
				// passes a *prop.Property[string] found in a row map
				// straight through, so a projection that hands every row
				// ONE shared handle gets no load-time signal and the rows
				// overwrite each other's message at runtime.
				//
				// THE REASON IS NOT THAT THE HANDLES ARE
				// INDISTINGUISHABLE. This comment said that, and it is
				// false: the sinks map and nestedArms both key by
				// *prop.Property[string], so a shared handle IS the same
				// pointer and a per-row handle is not — which is exactly
				// how two item TEMPLATES arming one sink is caught. The
				// real reason a two-ROW collision has no load-time signal
				// is narrower: ItemsView.Validate realizes exactly ONE
				// row during the build, so a second arm on the same
				// handle never happens while the nested record is open.
				//
				// That leaves two levers for whoever closes it — realize
				// a second row in Validate, or record scroll-time arms
				// behind the detach seam the spec scopes at :248 —
				// rather than the "closed by nature" the old sentence
				// implied. Round five retired the same wrong reason for
				// the alias guard; docs/markup-reference.md states what
				// is enforced. Raised in review of #459, twice.
				sinks: map[*prop.Property[string]]string{},
				// ROW-LOCAL for the same reason sinks is, and with the
				// same consequence: a row's Allow is judged against the
				// row's own sinks, not the page's. The page-versus-row
				// direction that IS covered is the sink one, through
				// outer and nested below. A row whose Allow set is the
				// page's failure channel is the remaining gap, and it is
				// named in the test file rather than left to be
				// discovered.
				allows: map[*prop.Property[string]]string{},
				// The PAGE's arms, visible but not writable, which is
				// the collision this row-local scoping left open: a
				// <Frozen> on the page and a <Frozen> in the template
				// arming one handle built clean, and the row's priming
				// publish erased the page's message during Build.
				outer: pageArmed,
				// The document's record, so a row realized BEFORE the
				// page's own <Frozen> — which the load-time throwaway row
				// always is when the list is declared first — is still
				// judged. It is a pointer whose flag is false once the
				// build returns, so scroll-time rows record nothing.
				nested: pageNested,
				// AND A CARRIER OF ITS OWN, because a ROW is a build that
				// can fail like any other and the page's carrier answers
				// the wrong question for it.
				//
				// Two discarded rows were arming, and both are the same
				// mistake — a subscription outliving the tree it was made
				// for. Sharing pagePending made the load-time row's arm
				// run whenever the PAGE succeeded; the load-time row is
				// ItemsView.Validate's throwaway probe, which is
				// discarded however well it builds, so its <Frozen> was
				// left publishing into the row's sink with an observer
				// subscribed to a component nothing holds. And at scroll
				// time pagePending is closed, so the arm would run WHERE
				// IT WAS BUILT — before the rest of the row could fail. A
				// row refused halfway left the same debris.
				//
				// A per-row carrier answers both: nothing is armed until
				// the row is a row.
				pending: rowPending,
			},
			ns:  ns,
			res: res,
			// RESET, and bounded by rowDepth instead. The previous round
			// inherited the ancestry here so the cycle check could see
			// across a row, which fixed a self-supplying source that
			// overflowed the stack and made a terminating tree-view
			// template a load error — the shape is legitimate and
			// identity cannot tell it from the shape that is not. See
			// MaxTemplateDepth, and the refusal at the top of this
			// factory. Raised in review of #490.
			controls: nil,
			rowDepth: rowDepth + 1,
			// THE DOCUMENT'S FS, because a row's markup came from the
			// same document the <ItemsView> did. fsys is what
			// Context.assets resolves a literal path against, and with it
			// nil the fallback is Includes — so <Image Src="logo.png">
			// inside a template failed with "no file system to load from
			// — this tree was built from bytes; use markup.Load", advice
			// the author had already taken, while the identical element
			// one line outside the template worked. <MenuItem Icon> and
			// <FileWatcher Paths> read the same seam. Raised in review of
			// #490.
			fsys: docFS,
			// The toast's wrapper when this factory is a toast template,
			// the enclosing toast's when it is a list inside one, nil
			// otherwise. See Context.wrapCommand.
			wrapCommand: wrap,
			declRow:     s,
		}
		if s != nil {
			item.declHome = s.home
		}
		w, err := build(row, item)
		if err != nil {
			// DROPPED, not run. The row is not going into any tree, so
			// neither is its subscription.
			return nil, err
		}
		// THE PROBE IS NOT A ROW. ItemsView.Validate realizes one
		// throwaway row during the page build to fail a bad template
		// binding at load, and discards it; the only factory call that
		// happens while the page's carrier is still open IS that probe,
		// because every real row is realized by the composer after Build
		// has returned. So the page's own open/closed flag answers "am I
		// the probe" without a second piece of state to keep in step.
		//
		// The probe still RECORDS, which is the half that must not be
		// dropped with it: arms.nested.record and the collide check run
		// where the <Frozen> is built, not here, so a page-versus-
		// template collision is still a load error. What the probe no
		// longer does is subscribe and publish.
		if !pagePending.inFlight() {
			rowPending.open = false
			rowPending.run()
		}
		if s != nil {
			s.register(item.Declared)
		}
		return w, nil
	}
}
