package serve

import (
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/WonderForgeLabs/gooey/markup"
)

// roleElements are the elements that build a role-set component. Tab is
// the pseudo-element <Tabs> reads.
var roleElements = map[string]bool{
	"VStack": true, "HStack": true, "Grid": true, "Border": true,
	"Tabs": true, "Tab": true, "Text": true, "Button": true,
	"Checkbox": true, "Toggle": true, "Segmented": true, "TextBox": true,
	"Image": true, "ProgressBar": true, "Gauge": true, "Spinner": true,
	"ItemsView": true,
}

// metaElements build no node: the Validate behaviour and the resource
// block.
var metaElements = map[string]bool{
	"Validate": true, "Resource": true, "Style": true, "Setter": true,
}

// propertySlots are the property elements an element may carry, by slot
// name. A slot not listed here is refused.
var propertySlots = map[string]string{"Behaviors": "", "Resources": "", "ItemTemplate": "ItemsView"}

// handlerRe matches a handler expression and captures its body after
// ns:Func; intoRe finds an `into` stage in a body whose backtick
// literals are blanked.
var (
	handlerRe  = regexp.MustCompile(`^\s*\{\{\s*[A-Za-z_][A-Za-z0-9_-]*\s*:\s*[A-Za-z_][A-Za-z0-9_]*(.*)\}\}\s*$`)
	backtickRe = regexp.MustCompile("`[^`]*`")
	intoRe     = regexp.MustCompile(`\|\s*into\b`)
)

// delivers reports whether v is a handler expression with an `into`
// stage, which writes its result into a property.
func delivers(v string) bool {
	m := handlerRe.FindStringSubmatch(v)
	return m != nil && intoRe.MatchString(backtickRe.ReplaceAllString(m[1], "``"))
}

// builtinElements are the names markup builds itself. Markup resolves a
// built-in name before the Includes convention, so an Include file named
// after one does not shadow it.
var builtinElements = map[string]bool{}

// eventAttrs are, by element, the attributes markup resolves as events
// (markup.KindCommand in the catalog).
var eventAttrs = map[string]map[string]bool{}

func init() {
	for _, e := range markup.BuiltinElements() {
		builtinElements[e.Name] = true
		for _, a := range e.Attrs {
			if a.Kind == markup.KindCommand {
				if eventAttrs[e.Name] == nil {
					eventAttrs[e.Name] = map[string]bool{}
				}
				eventAttrs[e.Name][a.Name] = true
			}
		}
	}
}

// Validate refuses markup a role-set client cannot draw. Served markup can
// come from an untrusted author, so the rule is an allowlist: only the
// role-set elements, their property elements, the Validate behaviour and
// the resource block (Resources, Resource, Style, Setter) are accepted, and
// every other element is refused by name for every kind. That includes
// terminal-only elements (Canvas, KeyBinding, MenuBar, ...), Includes,
// UserControls and host-registered elements. A registered element that
// shadows an allowed name is refused too, as is the Tooltip attribute and
// a literal Image Src (a file path in the host's FS). An Include named
// after a built-in element shadows nothing, because markup resolves the
// built-in first, so it is not refused. A Name given to two elements is
// refused: it identifies one node.
//
// Inputs inside an ItemsView row are read-only in role set v1, because
// the semantic tree builds its rows afresh and a value set on a row
// would be lost. So an ItemTemplate may not hold an input that carries
// its value attribute (TextBox Text, Checkbox or Toggle Checked,
// Segmented, Tabs or ItemsView Selected: the inputs table that also
// gives a node its "set" action), nor a handler that delivers its result
// into a property (`| into .Target`).
//
// Served markup reaches only the capabilities ctx grants it:
//
//   - an xmlns:prefix declaration must name a handler namespace in
//     ctx.Providers or a value namespace in ctx.ValueProviders. The process-global registries (markup.RegisterHandlers,
//     markup.RegisterValues) grant nothing here, and the language namespace
//     markup.XNamespace is refused too: served markup declares no
//     x:Property. serve.Open applies the same rule.
//   - in an event attribute, a {{prefix:Func …}} expression must be the
//     whole attribute, and its prefix must name a namespace in
//     ctx.Providers. In text or in any other attribute its prefix must name
//     one in ctx.ValueProviders.
//   - an event attribute is a handler expression or a {{.Path}} binding.
//     A bare name (Click="Save") would resolve against ctx.Handlers, the
//     host's code-behind, and is refused.
//
// kind must be KindPage, KindSheet or KindNotification. For
// KindNotification it also refuses a document that is not a
// notification: one or two Text (title, then body), at most one Image, at
// most one ProgressBar and at most three Button, inside optional VStack or
// HStack wrappers. Meta elements are not counted.
//
// It then builds the document with ctx, so a binding the context does not
// hold is the markup package's own load error. A syntax error is
// markup.Parse's error.
func Validate(src []byte, kind Kind, ctx *markup.Context) error {
	switch kind {
	case KindPage, KindSheet, KindNotification:
	default:
		return refuse("serve: %q is not a surface kind; a kind is %q, %q or %q", kind, KindPage, KindSheet, KindNotification)
	}
	root, err := markup.Parse(src)
	if err != nil {
		return err
	}
	ns, err := markup.Namespaces(src)
	if err != nil {
		return err
	}
	for _, prefix := range slices.Sorted(maps.Keys(ns)) {
		if uri := ns[prefix]; !granted(ctx, uri) && !grantedValues(ctx, uri) {
			return refuse("serve: xmlns:%s=%q is not a namespace the context grants; served markup may declare only those in Context.Providers and Context.ValueProviders", prefix, uri)
		}
	}
	w := &walker{kind: kind, ctx: ctx, space: root.Space, ns: ns, counts: map[string]int{}, names: map[string]bool{}}
	if err := w.walk(root, true); err != nil {
		return err
	}
	if kind == KindNotification {
		for _, r := range []struct {
			el  string
			max int
		}{{"Text", 2}, {"Image", 1}, {"ProgressBar", 1}, {"Button", 3}} {
			if w.counts[r.el] > r.max {
				return refuse("serve: a notification holds at most %d <%s>, the document has %d", r.max, r.el, w.counts[r.el])
			}
		}
		if w.counts["Text"] == 0 {
			return refuse("serve: a notification needs a title <Text>")
		}
	}
	_, err = markup.Build(src, ctx)
	return err
}

// granted reports whether ctx grants the handler namespace uri.
func granted(ctx *markup.Context, uri string) bool {
	return ctx != nil && ctx.Providers[uri] != nil
}

// grantedValues reports whether ctx grants the value namespace uri.
func grantedValues(ctx *markup.Context, uri string) bool {
	return ctx != nil && ctx.ValueProviders[uri] != nil
}

type walker struct {
	kind   Kind
	ctx    *markup.Context
	space  string
	ns     map[string]string
	counts map[string]int
	names  map[string]bool
	// inRow is set while the walk is inside an ItemTemplate.
	inRow bool
}

func (w *walker) walk(e markup.Element, isRoot bool) error {
	if !isRoot {
		if err := w.check(e); err != nil {
			return err
		}
	}
	if err := w.expressions(e); err != nil {
		return err
	}
	for _, c := range e.Children {
		if err := w.walk(c, false); err != nil {
			return err
		}
	}
	for slot, c := range e.Props {
		owner, ok := propertySlots[slot]
		if !ok || (owner != "" && owner != e.Name) {
			return refuse("serve: the property element <%s.%s> is not in role set v%d and cannot be served", e.Name, slot, RoleSetVersion)
		}
		outer := w.inRow
		w.inRow = outer || slot == "ItemTemplate"
		for _, k := range c.Children {
			if err := w.walk(k, false); err != nil {
				return err
			}
		}
		w.inRow = outer
	}
	return nil
}

func (w *walker) check(e markup.Element) error {
	if err := w.refusedName(e); err != nil {
		return err
	}
	if name := e.Attrs["Name"]; name != "" {
		if w.names[name] {
			return refuse("serve: the Name %q is given twice; a served Name identifies one node", name)
		}
		w.names[name] = true
	}
	if _, ok := e.Attrs["Tooltip"]; ok {
		return refuse("serve: the Tooltip attribute on <%s> has no role in role set v%d and cannot be served", e.Name, RoleSetVersion)
	}
	if e.Name == "Image" {
		if src := strings.TrimSpace(e.Attrs["Src"]); src != "" && !markup.IsBinding(src) {
			if markup.IsHandlerExpr(src) {
				return refuse("serve: <Image> Src %q is a namespace's picture; a served image names its blob with Ref", src)
			}
			return refuse("serve: <Image> Src %q is a file path; a served image names its blob with Ref", src)
		}
	}
	if w.inRow {
		if err := rowInput(e); err != nil {
			return err
		}
	}
	if metaElements[e.Name] || w.kind != KindNotification {
		return nil
	}
	switch e.Name {
	case "Text", "Image", "ProgressBar", "Button":
		w.counts[e.Name]++
	case "VStack", "HStack":
	default:
		return refuse("serve: <%s> is not allowed in a notification: only Text, Image, ProgressBar and Button, in VStack or HStack", e.Name)
	}
	return nil
}

// rowInput refuses e, an element inside an ItemTemplate, when it is an
// input that carries its value attribute or a handler that delivers into
// a property.
func rowInput(e markup.Element) error {
	for _, in := range inputs {
		if _, ok := e.Attrs[in.attr]; ok && in.element == e.Name {
			return refuse("serve: <%s %s> is inside an <ItemsView.ItemTemplate>; inputs in a served row are read-only in role set v%d", e.Name, in.attr, RoleSetVersion)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(e.Attrs)) {
		if v := e.Attrs[k]; delivers(v) {
			return refuse("serve: <%s %s=%q> delivers into a property inside an <ItemsView.ItemTemplate>; a served row cannot keep a value in role set v%d", e.Name, k, v, RoleSetVersion)
		}
	}
	return nil
}

// expressions refuses the namespace expressions and event values of e
// that reach past what the context grants.
func (w *walker) expressions(e markup.Element) error {
	for _, attr := range slices.Sorted(maps.Keys(e.Attrs)) {
		v := e.Attrs[attr]
		if !eventAttrs[e.Name][attr] {
			if err := w.grantedCalls(v, fmt.Sprintf("<%s %s>", e.Name, attr)); err != nil {
				return err
			}
			continue
		}
		switch {
		case strings.TrimSpace(v) == "":
		case markup.IsHandlerExpr(v):
			for _, p := range markup.ExpressionPrefixes(v) {
				if uri, ok := w.ns[p]; !ok || !granted(w.ctx, uri) {
					return refuse("serve: <%s %s=%q> calls the prefix %q, which names no handler namespace the context grants", e.Name, attr, v, p)
				}
			}
		case markup.IsBinding(v):
		default:
			return refuse("serve: <%s %s=%q> names a code-behind handler; served markup binds an event through a granted namespace ({{ns:Func …}}) or a {{.Path}} value", e.Name, attr, v)
		}
	}
	return w.grantedCalls(e.Text, fmt.Sprintf("the content of <%s>", e.Name))
}

// grantedCalls refuses a call in s, which is at where, of a value namespace that
// the context does not grant.
func (w *walker) grantedCalls(s, where string) error {
	for _, p := range markup.ExpressionPrefixes(s) {
		if uri, ok := w.ns[p]; !ok || !grantedValues(w.ctx, uri) {
			return refuse("serve: %s calls the prefix %q in a value position, and it names no value namespace the context grants", where, p)
		}
	}
	return nil
}

// refusedName reports why e's name is not served, or nil.
func (w *walker) refusedName(e markup.Element) error {
	if e.Space != "" && e.Space != w.space {
		return refuse("serve: <%s> is in the namespace %q, which is not role set v%d, and cannot be served", e.Name, e.Space, RoleSetVersion)
	}
	if kind := w.hostKind(e.Name); kind != "" {
		return refuse("serve: <%s> is %s, which is not in role set v%d and cannot be served", e.Name, kind, RoleSetVersion)
	}
	if !roleElements[e.Name] && !metaElements[e.Name] {
		return refuse("serve: <%s> is not in role set v%d and cannot be served", e.Name, RoleSetVersion)
	}
	return nil
}

// hostKind says what a name resolves to in the host's context, or "".
func (w *walker) hostKind(name string) string {
	if w.ctx == nil {
		return ""
	}
	if _, ok := w.ctx.Elements[name]; ok {
		return "a host-registered element"
	}
	if _, ok := w.ctx.Components[name]; ok {
		return "a host-registered element or UserControl"
	}
	if w.ctx.Includes != nil && !builtinElements[name] {
		if _, err := fs.Stat(w.ctx.Includes, strings.ToLower(name)+".gooey"); err == nil {
			return "an Include"
		}
	}
	return ""
}
