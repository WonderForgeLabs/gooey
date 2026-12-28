package markup

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey"
)

// attributedErr marks an error that already names the control it
// happened in, so an ENCLOSING control does not name itself over the
// top of it.
//
// The wrap this bounds was added in review of #490, and was right about
// the problem: buildComponent's both-maps refusal is written for one
// author holding both maps, and at the control seam there are two. It
// was wrong about the scope. Wrapping on every unwind frame stacked the
// package prefix once per level, and a self-include named one file four
// times:
//
//	markup: control card.gooey: markup: control card.gooey includes
//	itself: card.gooey → card.gooey — …
//
// The INNERMOST control is the one whose file the author opens, so it
// is the one that attributes; every frame above passes the error
// through untouched. An error that already names its own control says so
// by carrying an empty name here, and attributeControl leaves it alone:
// the cycle refusal below is the one site that does, because its message
// traces the whole loop. Everything else goes through attributeControl,
// which asks errors.As first — a setup is arbitrary Go and may itself
// have called markup.Load, whose error already names the control it
// failed in.
//
// attributeSetup is the exception and says why at its own site: the two
// names there are different facts, so it adds one over an
// already-attributed error and stops only when the name would REPEAT.
// This paragraph read as though the sentinel bound both seams, which is
// how the setup seam came to have no stop at all. Raised in review of
// #490.
type attributedErr struct {
	name string // "" when the wrapped error names its own control already
	err  error
}

func (e attributedErr) Error() string {
	if e.name == "" {
		return e.err.Error()
	}
	// One "markup: " on the sentence, not one per frame: the inner error
	// is a markup load error too, and its own prefix is the package's,
	// not a second speaker's.
	return "markup: control " + e.name + ": " + strings.TrimPrefix(e.err.Error(), "markup: ")
}

func (e attributedErr) Unwrap() error { return e.err }

// attributeControl names the control an error happened inside, once —
// for THIS package's own recursion, where a control inside a control
// would otherwise stack a name per frame and say nothing new.
//
// THE BUILDER PATH IS KNOWINGLY LEFT INNERMOST-ONLY, and it is the one
// case where "this package's own recursion" is not the whole truth about
// this call site: doc.build can also return an error produced by a
// REGISTERED Builder or ElementDef.Build, which is third-party Go on the
// same footing as a setup. A <PreviewPane Source="x.gooey"/> whose
// builder Loads that file returns an error already attributed to
// whatever failed inside it, errors.As finds the inner attributedErr
// here, and the control hosting the preview is never named — the same
// several-previews-one-message failure attributeSetup exists to end.
//
// It stays that way because the two paths are not symmetrical in what
// the caller can see. A setup is reached through runSetup, a seam this
// package owns and can wrap exactly once; a builder is reached through
// the element table, where the error could as easily be a bad attribute
// on the element itself — and naming the enclosing control for THAT
// would add a frame to every ordinary element error in the tree.
// Distinguishing "this builder loaded another document" from "this
// builder rejected its own attribute" needs a signal the Builder
// contract does not carry, which is a change to that contract and not a
// wording fix. Raised in review of #490.
func attributeControl(name string, err error) error {
	var a attributedErr
	if errors.As(err, &a) {
		return err
	}
	return attributedErr{name: name, err: err}
}

// attributeSetup names the control whose setup was running, ALWAYS, and
// the difference from attributeControl is the difference between the two
// call sites.
//
// doc.build is this package recursing into a control it found in the
// markup: the inner name locates the fault and every frame above it is
// structure the author can see for themselves. runSetup is arbitrary Go
// choosing a document of its own — a preview pane loading whatever file
// is selected, a control Loading a sibling — and there the two names are
// different facts: which file has the bad element, and which control's
// setup asked for it. Innermost-only answered the first and dropped the
// second, so several controls previewing one sub-document all produced
// the same message with no way back to the instantiation.
//
// The prefix does not double: attributedErr.Error trims the inner
// "markup: ", so two frames read "markup: control outer.gooey: control
// mid.gooey: unknown element <Nope>". Raised in review of #490, where
// the absence of the outer name had become a contract by being asserted.
func attributeSetup(name string, err error) error {
	// ONE NAME PER CONTROL, not one per FRAME — and a RECURSION CAN
	// RE-ENTER THE SAME SETUP, which is the case the unconditional wrap
	// missed. A control whose setup includes a document that reaches the
	// control again passes through this seam twice, so the same name
	// went on twice:
	//
	//	markup: control b.gooey: control b.gooey: control a.gooey
	//	includes itself: a.gooey → a.gooey — …
	//
	// which is the stacking attributedErr exists to end, arriving from
	// the one direction it did not cover. The cycle guard is what bounds
	// that recursion, so its refusal is exactly the error most likely to
	// come back through a re-entered setup. Raised in review of #490.
	//
	// The name == "" SENTINEL IS DELIBERATELY NOT HONOURED HERE, and
	// that is the difference from attributeControl rather than an
	// oversight: an error naming its own control answers "which file has
	// the fault", and this seam exists to add the other fact, "which
	// control's setup asked for that file". A cycle refusal traces the
	// loop but not the setup that entered it, so dropping the name here
	// would lose the only pointer back to the instantiation.
	var a attributedErr
	if errors.As(err, &a) && a.name == name {
		return err
	}
	return attributedErr{name: name, err: err}
}

// UserControl wraps a markup file + code-behind setup as a Builder, so
// a control registers like any custom component and instantiates as an
// element: <StoryList Stories="{{.Stories}}"/>.
//
// Context isolation is the contract: setup returns the instance's OWN
// Context — bindings inside the control's markup resolve against it,
// never against the page. Data crosses the boundary through element
// attributes, resolved in the PARENT context (see Context.BindingValue)
// to property handles the setup wires into its context or components.
// WHICH fields inherit is deliberately NOT written out here. This
// sentence used to say "Styles and Components", and by #314 the real set
// was ten — a hand-maintained list of two naming a partition of twelve,
// in the doc comment for the function that implements it. The partition
// lives in markup.boundaryPartition (boundaryfields_test.go), one row per
// field with its reason, checked against Context's own declaration; read
// that, and the assignments below, rather than a count in prose. Raised
// in review of #490, which found this copy and the reference doc's both
// stale in the change that fixed the behaviour.
//
// The two that do NOT cross are worth naming, because they are the
// contract rather than a detail: Values isolate — data crosses only
// through the declared surface — and Named is scoped per instance (like
// x:Name in templates).
//
// If the control's markup declares dependency properties with
// <x:Property>, they are resolved BEFORE setup runs and installed into
// the context setup returns; setup reads them through
// Context.DeclaredProperties and extends the surface with private
// members. A control that declares nothing behaves exactly as it always
// has: setup owns the whole context.
func UserControl(fsys fs.FS, name string, setup func(e Element, parent *Context) (*Context, error)) Builder {
	return control(fsys, name, setup, false)
}

// Include returns a Builder for a markup-only control — no code-behind.
//
// Without declarations the instance's attributes BECOME the control's
// context: each attribute resolves in the parent context (binding →
// property handle, literal → string) and is exposed under its attribute
// name. So <Card Title="{{.Header}}" Sub="details"/> gives card.gooey a
// context where {{.Title}} is the parent's Header handle and {{.Sub}}
// is a literal. Layout attributes (Width, Margin, Grid.Row, …) still
// apply to the instance and are not passed through.
//
// With <x:Property> declarations the surface is the declarations
// instead: attributes are type-checked against them, absent ones
// materialize their declared defaults, and an undeclared attribute is a
// load error. Same control tier, now with a checked contract.
func Include(fsys fs.FS, name string) Builder {
	return control(fsys, name, nil, true)
}

// indexOf returns where name first appears in chain, or -1. The chain is
// an ancestry, so it is short — a slice scan beats a map, and allocates
// nothing on the path every load takes.
func indexOf(chain []string, name string) int {
	for i, c := range chain {
		if c == name {
			return i
		}
	}
	return -1
}

// control is the shared instantiation path for both control tiers.
//
// Order is the contract (see docs/specs/2026-08-10-markup-declared-
// properties.md): declarations resolve the instance's attributes into a
// pre-populated context first, then setup runs and EXTENDS it. A setup
// that defines a value under a declared name is a load error — one
// source of truth for the public surface, the same reason a property
// system rejects double registration.
func control(fsys fs.FS, name string, setup func(e Element, parent *Context) (*Context, error), passThrough bool) Builder {
	return func(e Element, parent *Context) (gooey.Component, error) {
		// A control that is its own ancestor never stops instantiating:
		// card.gooey containing <Card/> made loadDocument → build →
		// control → loadDocument recurse until the process died with
		// "fatal error: stack overflow", at LOAD time, before a single
		// frame composed. This is the half of issue #216 that is decidable
		// statically, so it is decided statically: a load error naming the
		// loop, in the one place both control tiers pass through.
		//
		// The wysiwyg editor is why this is not a theoretical document. It
		// lets a user create card.gooey and drop <Card/> into it, which
		// makes the crash reachable by two ordinary actions — and a crash
		// skips Screen.Restore, so it costs the user their unsaved work and
		// their terminal modes.
		if i := indexOf(parent.controls, name); i >= 0 {
			// ALREADY ATTRIBUTED: this message names the control and the
			// whole loop, so an enclosing one prefixing itself to it says
			// nothing the sentence does not already say twice over.
			return nil, attributedErr{err: fmt.Errorf("markup: control %s includes itself: %s — a control cannot be its own ancestor, because instantiating it never terminates",
				name, strings.Join(append(append([]string{}, parent.controls[i:]...), name), " → "))}
		}
		// Variant-resolved like a page: a control specializes on the pixel
		// protocol by shipping card.sixel.gooey beside card.gooey, and the
		// instantiation site is unchanged either way.
		doc, err := loadDocument(fsys, resolveVariant(fsys, name, parent.Variant))
		if err != nil {
			return nil, err
		}
		// The packages a run loads are the page's to declare (spec
		// docs/specs/2026-12-21-gooey-packs-wasm.md §6.1); a control
		// reaches one through its own xmlns: instead.
		// The block's own faults come first, as in a page (spec §6.2's
		// row order).
		if doc.pkgs.Name != "" {
			if err := checkPackagesBlock(doc.pkgs); err != nil {
				return nil, &fileError{name: name, err: err}
			}
			return nil, &fileError{name: name, err: errors.New(errPackagesInControl)}
		}
		// The declared-surface registry is page-wide (see Context.Declared):
		// it is created on the topmost context the moment any control
		// instantiates, and every child context below shares the same map,
		// so a control built inside a control still records where the page
		// can see it.
		if parent.Declared == nil {
			parent.Declared = map[gooey.Component]DeclaredSurface{}
		}
		if doc.decls.present {
			if err := doc.decls.checkAttrs(name, e); err != nil {
				return nil, err
			}
		}
		declared, err := doc.decls.instantiate(name, e, parent)
		if err != nil {
			return nil, err
		}

		var child *Context
		if setup != nil {
			child, err = runSetup(setup, e, parent, declared)
			if err != nil {
				// attributeSetup, which names this control even when the
				// error already names one: a setup is arbitrary Go and
				// routinely calls markup.Load or markup.Build on a
				// document of ITS OWN choosing, so the inner name is a
				// different fact from this one. See attributeSetup.
				return nil, attributeSetup(name, err)
			}
		}
		if child == nil {
			child = &Context{}
		}
		if child.Values == nil {
			child.Values = map[string]any{}
		}
		// A control that declares nothing keeps the implicit surface:
		// every attribute passes through, unchecked, as it always has.
		if passThrough && !doc.decls.present {
			if err := passAttrs(e, parent, child.Values); err != nil {
				return nil, attributeControl(name, err)
			}
		}
		for _, d := range doc.decls.list {
			if _, dup := child.Values[d.Name]; dup {
				return nil, fmt.Errorf("markup: %s: dependency property %q — the code-behind setup also defines %q; declarations own the control's public surface, so a setup may extend it but not redefine it", name, d.Name, d.Name)
			}
			child.Values[d.Name] = declared[d.Name]
		}

		if child.Styles == nil {
			child.Styles = parent.Styles
		}
		// Resources are AMBIENT, and this line is the whole of that claim
		// (resources.go, and docs/specs/2026-08-10-styles-and-resources.md
		// "Control boundaries"). Values isolate: they cross only through the
		// declared surface. A theme does the opposite — a control inherits
		// the scope chain of the SITE that instantiated it, so <Card/> placed
		// inside a <Border.Resources> that redefines "accent" picks up that
		// accent without the page passing it, and without the control
		// declaring a property for it.
		//
		// Unconditional, not `if child.res.cur == nil`, because a setup func
		// has no way to set an unexported field: the zero value here means
		// "setup wrote nothing", never "setup chose isolation". A control
		// that wants to shadow the ambient chain does it the same way a page
		// does — by declaring <Gooey.Resources> in its own markup, which
		// doc.build pushes on top of what we install here.
		//
		// cur only. root is the DOCUMENT scope Context.Resource serves, and
		// it belongs to the page — the context Go code kept a pointer to and
		// calls Resource on. The child is a different struct, so nothing a
		// control declares can displace it; leaving root zero here says the
		// same thing from the other side, that a control's <Gooey.Resources>
		// is reachable from inside its own subtree and nowhere else.
		child.res.cur = parent.res.cur

		if child.Declared == nil {
			child.Declared = parent.Declared
			child.declHome = parent.declaredHome()
		}
		// A list in this control ends with the row this control is in.
		child.declRow = parent.declRow
		if child.Components == nil {
			child.Components = parent.Components
		}
		// THE DECLARED HALF OF THE SAME SEAM, and it was missing while
		// Components above was not (issue #314). Context.Elements is a
		// host element that DECLARES its surface; Context.Components is
		// the same registration without a schema. Only the second
		// crossed, so `<Meter Level="{{.N}}"/>` inside any control
		// failed to load with `unknown element <Meter>` while the
		// undeclared spelling of the same component worked — the
		// incentive exactly backwards from the one the catalog exists to
		// create.
		//
		// THE COST, and it is a document that used to load: a control
		// whose setup registers Components["X"] privately, on a page
		// that declares Elements["X"], now hits
		// markup.buildComponent's both-maps refusal instead of quietly
		// winning. That refusal is the right answer — which of the two
		// won would otherwise depend on the order of the ifs — but the
		// error names a collision the control author did not create.
		// The way out is to stop registering the private builder and
		// let the declared element through, or to declare the control's
		// own under a different name. Pinned by
		// TestAControlCannotShadowAPageDeclaredElement; raised in review
		// of #490.
		if child.Elements == nil {
			child.Elements = parent.Elements
		}
		if child.Handlers == nil {
			child.Handlers = parent.Handlers
		}
		// docs/markup-reference.md calls extending the <Validate>
		// vocabulary "a registration, exactly like Components and
		// Handlers". It was not one: an Include always starts from
		// &Context{}, so Rules was nil inside every control and
		// <Validate Email="true"/> failed naming only the built-ins.
		if child.Rules == nil {
			child.Rules = parent.Rules
		}
		if child.Providers == nil {
			child.Providers = parent.Providers
		}
		if child.ValueProviders == nil {
			child.ValueProviders = parent.ValueProviders
		}
		// A control cannot unseal what its page sealed.
		if parent.Sealed {
			child.Sealed = true
		}
		if child.Includes == nil {
			child.Includes = parent.Includes
		}
		if child.Dispatcher == nil {
			child.Dispatcher = parent.Dispatcher
		}
		// Dir is the PAGE's directory <Companion> resolves Dir/Log
		// against — the wording this branch corrected on Context.Dir and
		// in companion.go for leaving WHICH document ambiguous exactly
		// where the answer stops being obvious, and then left standing
		// here. Raised in review of #490. Unpropagated it was "", and
		// hostPath falls back to filepath.Clean — the process working
		// directory — so a companion declared in a control file quietly
		// ran somewhere else. Nothing restricts <Companion> to page
		// level, so this was reachable (issue #314).
		if child.Dir == "" {
			child.Dir = parent.Dir
		}
		// Variant is the PIXEL-PROTOCOL SPECIALIZATION, and this arm is
		// not redundant with the resolveVariant call above even though
		// that one reads parent.Variant directly.
		//
		// AT DEPTH 1 IT LOOKS REDUNDANT, WHICH IS WHY IT WAS MISSING. A
		// page instantiating <Inner/> resolves inner.sixel.gooey off the
		// PAGE's Variant and everything is right. One level down the
		// parent IS this child context, so a <Card/> that includes a
		// <Panel/> resolved the panel against "" — the plain file, on an
		// app that asked for sixel, with no error anywhere. Measured:
		// depth 1 gave SIXEL and depth 2 gave PLAIN. #314's own text
		// says "Variant is read off the parent directly, so only Dir
		// actually breaks", which is true at one level and false below
		// it.
		//
		// INHERITED WHEN THE CHILD LEAVES IT EMPTY, like every field in
		// this block: a setup returning a Context with its own Variant
		// keeps it. Variant is a string and the arm tests `== ""`, so
		// "nil" was the wrong word for it too. Flagged in review of
		// #490 alongside Dir's doc, which said "at every depth" of the
		// same guarded arm; the word itself corrected the round after.
		//
		// WHAT A SETUP'S OWN Variant GOVERNS IS ITS DESCENDANTS, NOT
		// ITSELF, and the asymmetry is worth the sentence because it is
		// the depth surprise above pointing the other way. This
		// control's document was already chosen: resolveVariant runs on
		// the parent's Variant at the loadDocument call near the top of
		// this function, before runSetup produces the child at all. So
		// <Card/> on a plain page, with a setup returning
		// Context{Variant: "sixel"}, gets card.gooey — and a <Panel/>
		// inside it gets panel.sixel.gooey. A setup cannot retroactively
		// choose the file it was loaded from; it can only redirect what
		// it instantiates. Raised in review of #490.
		if child.Variant == "" {
			child.Variant = parent.Variant
		}
		// THE ARM SCOPE IS PAGE-WIDE, so it crosses this boundary the
		// same way Declared does — and armScope.sinks' own doc comment
		// already promised it did ("a nested Load inherits the outermost
		// map, so two controls sharing a sink are still caught"). It did
		// not: this function built a fresh child and propagated
		// everything but, so the child's document.build found nil and
		// allocated its own.
		//
		// Two panes over one status line is the surface <Frozen> was
		// built for and exactly what an <Include> is for, so it is the
		// collision the page guard exists to catch — one boundary over,
		// where nothing looked. The own-last-value compare does not
		// cover it either: A's message genuinely changes ("err" -> ""),
		// and that is the value that erases B.
		//
		// ONE ASSIGNMENT, and that is the point of the struct rather
		// than a saving. Three rounds of review landed here in turn:
		// sinks first, then outer AND the nested record — dropping the
		// two members that say "you are inside a row" gave a UserControl
		// instantiated from an item template a child Context that looked
		// like a page, checked nothing against the page's arms and
		// recorded nothing for the end-of-build judgement — and then the
		// pending arms, whose absence let a control's <Frozen> arm
		// immediately and leak exactly what armScope.pending exists to
		// stop. Copying the struct cannot omit the fourth.
		//
		// UNCONDITIONAL, not `if child.arms.sinks == nil`. A child
		// Context is constructed fresh here, so the field is always
		// zero — but a guard would read as though a caller could supply
		// one and be honoured, and a control that arrived with its own
		// scope is precisely the case that must NOT be allowed to opt
		// out of the page's set. Raised in review of #459.
		child.arms = parent.arms
		// A control's literal asset paths (Image Src) resolve against
		// the FS its OWN markup came from, the same isolation its
		// bindings get: the file that names the asset is the file the
		// path is relative to.
		child.fsys = fsys
		// Extend the ancestry, and force the copy: the three-index slice
		// caps the parent's slice at its own length, so append always
		// allocates rather than writing into the parent's backing array.
		//
		// Be precise about why, because the obvious reason is wrong. Two
		// sibling <Card/> elements CANNOT corrupt each other by sharing an
		// array: the walk is depth-first and single-goroutine, so the
		// first sibling's whole subtree is built before the second
		// appends over the slot. The real hazard is a context that
		// OUTLIVES its build — itemsview.go captures one and builds rows
		// from it later — where a sibling appending in the meantime would
		// rewrite ancestry the retained context still points at.
		//
		// TestAControlsAncestryIsNotAliasedByItsSiblings is what
		// discriminates it, and it has to reach past the load path to do
		// so: a registered element records the slice its control was
		// handed and the contents at that moment, standing in for the
		// retained row context, and compares them once Load has returned.
		// Four levels deep, because append leaves no spare slot to fight
		// over until growth has over-allocated.
		child.controls = append(parent.controls[:len(parent.controls):len(parent.controls)], name)
		// AND THE ROW DEPTH, which is the other half of the ancestry
		// now that a row seam resets `controls` rather than extending
		// it. A recursive template descends through a control
		// instantiation at every level, so a counter that stopped here
		// would count one seam and then reset — which is a stack
		// overflow at load, not a refusal. See MaxTemplateDepth.
		child.rowDepth = parent.rowDepth
		// AND THE TOAST'S COMMAND WRAPPER: a control instantiated inside
		// a <ToastHost.ToastTemplate> is still inside the toast, so its
		// buttons dismiss it like the template's own. Unconditional for
		// the reason arms is: a control cannot opt out of the toast it
		// was placed in.
		child.wrapCommand = parent.wrapCommand
		w, err := doc.build(child)
		if err != nil {
			// ATTRIBUTED TO THE CONTROL, the way the setup-error path
			// above already is. The both-maps refusal this file's Elements
			// arm describes is the case that made it necessary: the page
			// declared Elements["X"], the control's setup registered
			// Components["X"], and neither author wrote a duplicate — so a
			// bare "<X> is registered in both" reaches the one person who
			// can act on it as a sentence about a page they may not own.
			// ONCE, at the innermost control: see attributeControl for why
			// every frame above it passes the error through untouched.
			return nil, attributeControl(name, err)
		}
		if len(doc.decls.list) > 0 {
			surface := DeclaredSurface{Control: name, Props: make([]DeclaredProp, 0, len(doc.decls.list))}
			for _, d := range doc.decls.list {
				surface.Props = append(surface.Props, DeclaredProp{Declaration: d, Handle: declared[d.Name]})
			}
			parent.Declared[w] = surface
		}
		return w, nil
	}
}

// runSetup calls a code-behind setup with the declared handles visible
// on the parent context for exactly the duration of the call — the same
// document-scoped save/restore the xmlns table uses, so a setup that
// itself instantiates a control cannot see the wrong declarations.
func runSetup(setup func(e Element, parent *Context) (*Context, error), e Element, parent *Context, declared map[string]any) (*Context, error) {
	prev := parent.declared
	parent.declared = declared
	defer func() { parent.declared = prev }()
	return setup(e, parent)
}

// passAttrs is the undeclared (implicit) surface: attributes resolved in
// the parent and exposed under their own names.
func passAttrs(e Element, parent *Context, vals map[string]any) error {
	for k, v := range e.Attrs {
		if layoutAttr(k) || k == "Name" || k == "Tooltip" {
			// Like the layout attributes, Tooltip="..." decorates the
			// INSTANCE (applyTooltipShorthand attaches it) and does not
			// cross the control boundary as a value.
			continue
		}
		if isHandlerExpr(v) {
			// A handler expression is resolved in the PARENT — that is
			// the document whose xmlns table declares the prefix — and
			// the resulting Command crosses the boundary as an ordinary
			// value, so the child binds it with {{.Attr}} like any other
			// delegate.
			cmd, err := parent.Command(v)
			if err != nil {
				return fmt.Errorf("attribute %s: %w", k, err)
			}
			vals[k] = cmd
		} else if bindRe.MatchString(v) || isCondExpr(v) {
			// A conditional is gated here for the same reason a binding
			// is, and the cost of omitting it is worse than a wrong
			// error: the else branch below stores the attribute as a
			// literal STRING, so <Card Ready="{{and .A .B}}"/> would hand
			// the child the seventeen characters rather than a handle,
			// and the child's {{.Ready}} would render them.
			h, err := parent.BindingValue(v)
			if err != nil {
				return fmt.Errorf("attribute %s: %w", k, err)
			}
			vals[k] = h
		} else {
			vals[k] = v
		}
	}
	return nil
}

// DeclaredProperties returns the dependency properties declared by the
// control currently being instantiated, already resolved against the
// instance's attributes into typed *prop.Property handles.
//
// It is valid only inside a UserControl setup func, called on the
// PARENT context handed to that func — the same document-scoped
// hand-off the xmlns table uses. A control with no declarations sees an
// empty map, and outside a setup call it is nil.
//
// Setup reads these to build private computeds over the control's
// public surface. The framework installs them into the control's
// context afterwards, so setup must not copy them into its own Values:
// that is the collision a declared surface rejects.
func (ctx *Context) DeclaredProperties() map[string]any { return ctx.declared }

func layoutAttr(k string) bool {
	switch k {
	case "Width", "Height", "Margin", "HAlign", "VAlign", "Visibility":
		return true
	}
	return strings.HasPrefix(k, "Grid.") || strings.HasPrefix(k, "Canvas.")
}

// Command resolves an event attribute to a gooey.Action — now three
// halves of the event-binding split. A handler expression
// (Click="{{net:Get .Url | into .Body}}") resolves through the
// document's xmlns table to a registered HandlerProvider, so the
// behavior itself is declared in markup. A binding expression
// (Click="{{.Save}}") resolves a func-valued entry in the context, so
// the delegate lives in the viewmodel and markup-only controls can wire
// events with no code-behind at all. A bare name (Click="OnSave")
// resolves against Handlers, the code-behind registry. An empty
// attribute is not an error — it means the element has no command.
//
// The binding form accepts anything that implements Action, which is
// what makes a conditional command transparent to markup: a viewmodel
// that hands out gooey.NewCommand(save).When(dirty) instead of a bare
// func changes nothing in the document, and the Button on the other end
// starts painting itself disabled.
func (ctx *Context) Command(attr string) (gooey.Action, error) {
	return ctx.command(attr)
}

// InvokeCommand is Command for an attribute that names what to do when
// the user INVOKES the element: Button Click, KeyBinding Command,
// MenuItem Command, ItemsView Activate. Inside a toast such a command
// dismisses the toast after it runs (see Context.wrapCommand). Every
// other command attribute — a TextBox's Changed, a Timer's Tick, a
// list's SelectionChanged — goes through Command and leaves the toast
// up, because it fires on its own or on every keystroke, and a toast
// that closed on the first character typed into it could hold no form.
func (ctx *Context) InvokeCommand(attr string) (gooey.Action, error) {
	a, err := ctx.command(attr)
	if a != nil && err == nil && ctx.wrapCommand != nil {
		a = ctx.wrapCommand(a)
	}
	return a, err
}

func (ctx *Context) command(attr string) (gooey.Action, error) {
	if strings.TrimSpace(attr) == "" {
		return nil, nil
	}
	if isHandlerExpr(attr) {
		x, err := parseHandlerExpr(attr)
		if err != nil {
			return nil, err
		}
		return ctx.handlerCommand(x)
	}
	if bindRe.MatchString(attr) {
		v, err := ctx.BindingValue(attr)
		if err != nil {
			return nil, err
		}
		switch f := v.(type) {
		case gooey.Action: // gooey.Command and *gooey.Cmd both land here
			return f, nil
		case func():
			return gooey.Command(f), nil
		}
		return nil, fmt.Errorf("markup: %s is %T; need gooey.Command, *gooey.Cmd or func()", attr, v)
	}
	if c, ok := ctx.Handlers[attr]; ok {
		return c, nil
	}
	return nil, fmt.Errorf("markup: no handler %q registered", attr)
}

// BindingValue resolves an attribute binding like "{{.Stories}}"
// against this context and returns the raw context value — typically a
// *prop.Property[T] handle. This is the parent side of the UserControl
// data hand-off.
//
// A conditional expression ({{not .Empty}}, {{and .A .B}}, cond.go) is
// resolved here too, and returns a freshly compiled
// *prop.Property[bool]. Wiring it at THIS seam rather than at each
// attribute is what makes the grammar reach every one-way bool
// attribute in the vocabulary at once — IsEnabled, Visibility, and
// anything a third-party element reads through Attr or boundProp — with
// no per-element opt-in to forget. The two grammars are disjoint by
// their first token, so the order of these branches is not load-bearing;
// asking the conditional first only means a malformed one gets the
// conditional's own error instead of "not a binding expression".
//
// The value it returns is a COMPUTED, which the caller inherits: a
// two-way binder handed one will panic on write. That is why nothing
// here rejects it — the check belongs in the binders that write
// (prop.Property.Settable), and it has to cover ordinary computed
// handles in the same change or it will read as a conditional defect.
func (ctx *Context) BindingValue(attr string) (any, error) {
	if isCondExpr(attr) {
		h, err := ctx.condHandle(attr)
		if err != nil {
			return nil, err
		}
		return h, nil
	}
	m := bindRe.FindStringSubmatch(attr)
	if m == nil {
		return nil, fmt.Errorf("markup: %q is not a binding expression", attr)
	}
	return resolve(ctx.Values, m[1])
}

// WatchAll polls several markup files and calls rebuild on any change.
// One page rebuild covers every control instance, since UserControls
// re-instantiate during Load. Returns a stop function.
//
// rebuild runs on the polling goroutine, so it may only signal: the Load
// belongs on the UI goroutine.
func WatchAll(fsys fs.FS, names []string, rebuild func()) func() {
	stop := make(chan struct{})
	go func() {
		last := map[string]time.Time{}
		for _, n := range names {
			if st, err := fs.Stat(fsys, n); err == nil {
				last[n] = st.ModTime()
			}
		}
		t := time.NewTicker(300 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				for _, n := range names {
					st, err := fs.Stat(fsys, n)
					if err != nil || !st.ModTime().After(last[n]) {
						continue
					}
					last[n] = st.ModTime()
					rebuild()
					break
				}
			}
		}
	}()
	return func() { close(stop) }
}
