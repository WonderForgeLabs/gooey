package markup

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/prop"
)

// Handler namespaces: behavior declared in markup, with no app code.
//
// An event attribute can name a *provider* function instead of a
// viewmodel delegate:
//
//	<Gooey xmlns:net="gooey.dev/handlers/net">
//	  <Button Content="fetch" Click="{{net:Get .Url | into .Body}}"/>
//
// The prefix resolves through the document's xmlns table to a URI, the
// URI resolves through a process-wide registry to a HandlerProvider,
// and the provider turns the call into a gooey.Command. Nothing about
// the mechanism is reflective: providers are typed factories, arguments
// are property handles resolved at build time, and the result target is
// a handle too.
//
// Registration is the capability grant. Markup can only invoke
// namespaces the *host app* registered, so a page loaded from an
// untrusted fs.FS reaches exactly the capabilities its host chose to
// hand it — the lens model. An undeclared prefix or an unregistered URI
// is a load-time error naming what was missing, never a silent no-op.

// HandlerProvider turns one {{ns:Func …}} expression into a Command.
//
// NewCommand runs at BUILD time, once per expression, so everything
// resolvable is resolved before the UI is live: bad arity, bad argument
// types, and unknown functions are load errors, not surprises on click.
// The returned Command is what runs on each event. One that answers later,
// from another goroutine, takes Target.ForCall before it starts it.
type HandlerProvider interface {
	NewCommand(c *Call) (gooey.Command, error)
}

// HandlerFunc adapts a plain function to HandlerProvider, for providers
// with no configuration of their own.
type HandlerFunc func(c *Call) (gooey.Command, error)

func (f HandlerFunc) NewCommand(c *Call) (gooey.Command, error) { return f(c) }

// TypedProvider is a HandlerProvider or ValueProvider that takes values of
// every type a page can hold, and not only text. For one, a call loads
// with an argument no binding can render (a list of records, say), which
// it reads from Arg.Raw, and with an `into` target of any type, which it
// sets through Target.Raw and Target.Post. It must refuse by name, at
// load, a type it cannot use. For any other provider both are load errors.
type TypedProvider interface {
	// TypedCalls does nothing: it marks the provider.
	TypedCalls()
}

// Call is one parsed handler expression handed to a provider.
type Call struct {
	// Prefix and URI are the namespace it was invoked through.
	Prefix, URI string
	// Fn is the function name after the colon ("Get", "Activity").
	Fn string
	// Args are the call arguments, left to right.
	Args []Arg
	// Target is the `| into .Path` destination; check Valid before use.
	Target Target
	// Ctx is the binding context the expression was built in.
	Ctx *Context
	// Dispatcher marshals work onto the UI goroutine. Providers that
	// touch properties from a background goroutine MUST go through it
	// (Target.Deliver already does).
	Dispatcher *gooey.Dispatcher
}

// Arg is one argument of a handler expression: a backtick literal, or a
// `.Path` bound to a context value.
//
// A path argument holds the *handle*, not a snapshot — String() reads it
// at invoke time, which is the same lvalue semantics as every other
// binding. Read it on the UI goroutine (inside the Command), before
// handing anything to a background goroutine.
type Arg struct {
	// Path is the source path for a bound argument ("" for literals).
	Path string
	// Raw is the context value a path resolved to — a *prop.Property[T]
	// handle or a plain value. Providers needing a type other than
	// string type-switch on it; there is no reflection here.
	Raw any

	// read renders Raw, built once at load time by textSource. Nil for
	// literals.
	read  func() string
	lit   string
	isLit bool
}

// IsLiteral reports whether the argument came from a backtick literal.
func (a Arg) IsLiteral() bool { return a.isLit }

// String returns the argument's current value. Literals are constant;
// bound arguments read their property, so call this on the UI goroutine.
//
// It is total: argument types are validated when the expression is
// built, so an Arg that exists can always produce a string. The one Arg
// that has none is a TypedProvider's, of a type text cannot show: it is
// "" here, and Renders reports it.
//
// The rendering is textSource's, not this file's — the same function
// {{.Path}} in a Text uses. That is deliberate: a float64 handed to a
// handler and the same float64 printed in a label must not disagree, and
// the only way to guarantee that is to have one type switch rather than
// two that are meant to match.
func (a Arg) String() string {
	if a.isLit {
		return a.lit
	}
	if a.read != nil {
		return a.read()
	}
	return ""
}

// Renders reports whether the argument has a text form, which String
// gives. Only a TypedProvider is handed one that has not.
func (a Arg) Renders() bool { return a.isLit || a.read != nil }

// Target is a handler's result destination: a property handle resolved
// at build time from `| into .Path`.
type Target struct {
	path string
	raw  any
	p    *prop.Property[string] // raw, when it is one
	errs *prop.Property[string] // for a raw that is not
	d    *gooey.Dispatcher
	call uint64 // which call it is for; 0 when it is for no one call
}

// calls numbers the calls that start, in the whole process: two pages can
// hold one property.
var calls atomic.Uint64

// ForCall is the target for one call. Take it in the Command, each time it
// runs, and deliver that call's results to it:
//
//	return func() {
//		u, target := src.String(), target.ForCall()
//		go func() { target.Deliver(get(u)) }()
//	}
//
// Calls end in any order. When a call that started later has answered, what
// Deliver and Post are given for this one is passed over, a failure's text
// too, so the property keeps the answer to the last thing asked. That holds
// for every event site and page that has the same property as its target.
// The call itself runs on, and it may deliver more than once ("loading",
// then the result).
//
// Without ForCall nothing says which call a result belongs to, so the
// target shows it when it comes.
func (t Target) ForCall() Target {
	t.call = calls.Add(1)
	return t
}

// current reports whether no later call has answered. UI goroutine only.
func (t Target) current() bool {
	p, ok := t.raw.(interface{ Supersede(uint64) bool })
	return t.call == 0 || !ok || p.Supersede(t.call)
}

// Valid reports whether an `into` target was declared.
func (t Target) Valid() bool { return t.raw != nil }

// Path is the source path of the target, for error messages.
func (t Target) Path() string { return t.path }

// Raw is the target's handle: a *prop.Property[string], or for a
// TypedProvider whatever the path names.
func (t Target) Raw() any { return t.raw }

// Errors is where a TypedProvider says why a target that is not text was
// not set, since that target cannot show it: the string property named
// like the target with "Error" after it, which the page must declare. It
// is nil for a text target, which shows its own error.
func (t Target) Errors() *prop.Property[string] { return t.errs }

// Post runs set on the UI goroutine, where a TypedProvider sets the
// target. It is safe to call from any goroutine. For a target from ForCall
// it does not run set once a later call has answered. A nil set is nothing.
func (t Target) Post(set func()) {
	if t.d == nil || set == nil {
		return
	}
	t.d.Post(func() {
		if t.current() {
			set()
		}
	})
}

// Deliver Sets the target property with the handler's result. It is
// safe to call from any goroutine: the Set is queued on the Dispatcher
// and runs on the UI loop, which is what keeps async handlers inside
// the UI-goroutine confinement rule. Delivering to an absent target is
// a no-op, so providers need not branch on Valid. It is for a text
// target; a TypedProvider sets any other with Post. An async handler
// delivers to its call's own target (ForCall).
func (t Target) Deliver(s string) {
	if t.p == nil {
		return
	}
	t.Post(func() { t.p.Set(s) })
}

var (
	providersMu sync.RWMutex
	providers   = map[string]HandlerProvider{}
)

// RegisterHandlers grants markup the capability to invoke a namespace:
// after this call, any document declaring xmlns:x="uri" can bind events
// to {{x:Func …}}. Registering the same URI again replaces the
// provider. Safe for concurrent use, though the normal place to call it
// is app startup.
func RegisterHandlers(uri string, p HandlerProvider) {
	providersMu.Lock()
	defer providersMu.Unlock()
	if p == nil {
		delete(providers, uri)
		return
	}
	providers[uri] = p
}

// RegisteredHandlers lists the granted namespace URIs, sorted. For
// diagnostics and for the error a document gets when it asks for one
// that was not granted.
func RegisteredHandlers() []string {
	providersMu.RLock()
	defer providersMu.RUnlock()
	uris := make([]string, 0, len(providers))
	for u := range providers {
		uris = append(uris, u)
	}
	sort.Strings(uris)
	return uris
}

// providerFor resolves a namespace URI: the context's own grant first,
// then the process-global registry unless the context is Sealed. A nil
// ctx consults only the registry.
func (ctx *Context) providerFor(uri string) (HandlerProvider, bool) {
	if ctx != nil {
		if p, ok := ctx.Providers[uri]; ok && p != nil {
			return p, true
		}
		if ctx.Sealed {
			return nil, false
		}
	}
	return lookupProvider(uri)
}

// grantedHandlers lists a sealed context's handler namespaces, sorted,
// for the error a document gets when it asks for one that was not
// granted.
func (ctx *Context) grantedHandlers() []string {
	uris := make([]string, 0, len(ctx.Providers))
	for u := range ctx.Providers {
		uris = append(uris, u)
	}
	sort.Strings(uris)
	return uris
}

func lookupProvider(uri string) (HandlerProvider, bool) {
	providersMu.RLock()
	defer providersMu.RUnlock()
	p, ok := providers[uri]
	return p, ok
}

// handlerCommand resolves a parsed expression against the document's
// namespace table and the provider registry, then asks the provider for
// its Command. Every failure here is a load-time failure.
func (ctx *Context) handlerCommand(x *handlerExpr) (gooey.Command, error) {
	uri, ok := ctx.ns[x.Prefix]
	if !ok {
		// TO THE DOCUMENT, not to the root element. A declaration on
		// ANY element is document-wide (ctx.ns is one flat table merged
		// in document order), which is what
		// TestAPrefixDeclaredBelowTheRootIsDocumentWide pins and what
		// the designer relies on: it has no envelope node to write one
		// on, so it puts prefixed declarations on the user's root
		// element instead. The old wording sent an author following it
		// to the one place the designer cannot edit. Raised in review
		// of #501.
		return nil, fmt.Errorf("markup: undeclared namespace prefix %q — add xmlns:%s=\"…\" to an element of this document", x.Prefix, x.Prefix)
	}
	p, ok := ctx.providerFor(uri)
	if !ok && ctx.Sealed {
		return nil, fmt.Errorf("markup: namespace %q (prefix %q) is not granted to this sealed context. Granted: %v", uri, x.Prefix, ctx.grantedHandlers())
	}
	if !ok {
		return nil, fmt.Errorf("markup: namespace %q (prefix %q) has no registered handler provider; the host app must call markup.RegisterHandlers(%q, …). Granted: %v",
			uri, x.Prefix, uri, RegisteredHandlers())
	}
	if ctx.Dispatcher == nil {
		return nil, fmt.Errorf("markup: {{%s:%s …}} needs a Dispatcher: handler results are Set on the UI goroutine, so Context.Dispatcher must be set", x.Prefix, x.Fn)
	}

	_, typed := p.(TypedProvider)
	args := make([]Arg, len(x.Args))
	for i, a := range x.Args {
		arg, err := ctx.resolveArg(a, typed)
		if err != nil {
			return nil, fmt.Errorf("markup: {{%s:%s …}} argument %d: %w", x.Prefix, x.Fn, i+1, err)
		}
		args[i] = arg
	}

	var target Target
	if x.Into != "" {
		v, err := resolve(ctx.Values, x.Into)
		if err != nil {
			return nil, fmt.Errorf("markup: {{%s:%s … | into .%s}}: %w", x.Prefix, x.Fn, x.Into, err)
		}
		h, ok := v.(*prop.Property[string])
		target = Target{path: x.Into, raw: v, p: h, d: ctx.Dispatcher}
		switch {
		case ok:
		case !typed:
			return nil, fmt.Errorf("markup: {{%s:%s … | into .%s}}: target is %T; need *prop.Property[string]", x.Prefix, x.Fn, x.Into, v)
		default:
			// A property that is not text has no way to say that a call
			// failed, and a failure nobody sees looks like a slow one.
			ev, _ := resolve(ctx.Values, x.Into+"Error")
			if target.errs, ok = ev.(*prop.Property[string]); !ok {
				return nil, fmt.Errorf(`markup: {{%s:%s … | into .%s}}: .%s is %T, which cannot show an error; add a string property %sError beside it for one`,
					x.Prefix, x.Fn, x.Into, x.Into, v, x.Into)
			}
		}
	}

	cmd, err := p.NewCommand(&Call{
		Prefix: x.Prefix, URI: uri, Fn: x.Fn,
		Args: args, Target: target, Ctx: ctx, Dispatcher: ctx.Dispatcher,
	})
	if err != nil {
		return nil, fmt.Errorf("markup: {{%s:%s …}}: %w", x.Prefix, x.Fn, err)
	}
	if cmd == nil {
		return nil, fmt.Errorf("markup: provider for %q returned no command for %s", uri, x.Fn)
	}
	return cmd, nil
}

// resolveArg turns one argument token into an Arg, failing the load if a
// bound path is missing or is not a type Arg.String can render.
//
// The accepted vocabulary is textSource's — every type a binding can
// render, not only the string ones. An argument list narrower than a
// Text's was never a decision: it was an artifact of Arg holding a
// string switch of its own, and it made {{str:Pad .Count `4`}} a load
// failure over a perfectly renderable int. Deferring to textSource fixes
// that and makes the two paths incapable of drifting.
//
// Providers that need the value's actual TYPE (prop:Toggle needs a bool,
// prop:Add needs a number) still type-switch on Arg.Raw and reject what
// they cannot use — at load time, by name. Widening what Arg can render
// does not widen what an operation accepts.
//
// typed is for a TypedProvider's call, whose argument may be of a type
// with no text form.
func (ctx *Context) resolveArg(t token, typed bool) (Arg, error) {
	if t.kind == tokLiteral {
		return Arg{lit: t.text, isLit: true}, nil
	}
	v, err := resolve(ctx.Values, t.text)
	if err != nil {
		return Arg{}, err
	}
	read, ok := textSource(v)
	if !ok && !typed {
		return Arg{}, fmt.Errorf(".%s is %T; a handler argument must be a value a binding can render — the same vocabulary {{.%s}} in a Text accepts", t.text, v, t.text)
	}
	return Arg{Path: t.text, Raw: v, read: read}, nil
}
