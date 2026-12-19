package serve

import (
	"fmt"
	"io/fs"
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

// Validate refuses markup a role-set client cannot draw. Served markup can
// come from an untrusted author, so the rule is an allowlist: only the
// role-set elements, their property elements, the Validate behaviour and
// the resource block (Resources, Resource, Style, Setter) are accepted, and
// every other element is refused by name for every kind. That includes
// terminal-only elements (Canvas, KeyBinding, MenuBar, ...), Includes,
// UserControls and host-registered elements. A registered element or
// Include that shadows an allowed name is refused too, as is the Tooltip
// attribute and a literal Image Src (a file path in the host's FS). A
// Name given to two elements is refused: it identifies one node.
//
// For KindNotification it also refuses a document that is not a
// notification: one or two Text (title, then body), at most one Image, at
// most one ProgressBar and at most three Button, inside optional VStack or
// HStack wrappers. Meta elements are not counted.
//
// It then builds the document with ctx, so a binding the context does not
// hold is the markup package's own load error. A syntax error is
// markup.Parse's error.
func Validate(src []byte, kind Kind, ctx *markup.Context) error {
	root, err := markup.Parse(src)
	if err != nil {
		return err
	}
	w := &walker{kind: kind, ctx: ctx, space: root.Space, counts: map[string]int{}, names: map[string]bool{}}
	if err := w.walk(root, true); err != nil {
		return err
	}
	if kind == KindNotification {
		for _, r := range []struct {
			el  string
			max int
		}{{"Text", 2}, {"Image", 1}, {"ProgressBar", 1}, {"Button", 3}} {
			if w.counts[r.el] > r.max {
				return fmt.Errorf("serve: a notification holds at most %d <%s>, the document has %d", r.max, r.el, w.counts[r.el])
			}
		}
		if w.counts["Text"] == 0 {
			return fmt.Errorf("serve: a notification needs a title <Text>")
		}
	}
	_, err = markup.Build(src, ctx)
	return err
}

type walker struct {
	kind   Kind
	ctx    *markup.Context
	space  string
	counts map[string]int
	names  map[string]bool
}

func (w *walker) walk(e markup.Element, isRoot bool) error {
	if !isRoot && e.Space != markup.XNamespace {
		if err := w.check(e); err != nil {
			return err
		}
	}
	for _, c := range e.Children {
		if err := w.walk(c, false); err != nil {
			return err
		}
	}
	for slot, c := range e.Props {
		owner, ok := propertySlots[slot]
		if !ok || (owner != "" && owner != e.Name) {
			return fmt.Errorf("serve: the property element <%s.%s> is not in role set v%d and cannot be served", e.Name, slot, RoleSetVersion)
		}
		for _, k := range c.Children {
			if err := w.walk(k, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *walker) check(e markup.Element) error {
	if err := w.refusedName(e); err != nil {
		return err
	}
	if name := e.Attrs["Name"]; name != "" {
		if w.names[name] {
			return fmt.Errorf("serve: the Name %q is given twice; a served Name identifies one node", name)
		}
		w.names[name] = true
	}
	if _, ok := e.Attrs["Tooltip"]; ok {
		return fmt.Errorf("serve: the Tooltip attribute on <%s> has no role in role set v%d and cannot be served", e.Name, RoleSetVersion)
	}
	if e.Name == "Image" {
		if src := strings.TrimSpace(e.Attrs["Src"]); src != "" && !strings.HasPrefix(src, "{{") {
			return fmt.Errorf("serve: <Image> Src %q is a file path; a served image names its blob with Ref", src)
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
		return fmt.Errorf("serve: <%s> is not allowed in a notification: only Text, Image, ProgressBar and Button, in VStack or HStack", e.Name)
	}
	return nil
}

// refusedName reports why e's name is not served, or nil.
func (w *walker) refusedName(e markup.Element) error {
	if e.Space != "" && e.Space != w.space {
		return fmt.Errorf("serve: <%s> is in the namespace %q, which is not role set v%d, and cannot be served", e.Name, e.Space, RoleSetVersion)
	}
	if kind := w.hostKind(e.Name); kind != "" {
		return fmt.Errorf("serve: <%s> is %s, which is not in role set v%d and cannot be served", e.Name, kind, RoleSetVersion)
	}
	if !roleElements[e.Name] && !metaElements[e.Name] {
		return fmt.Errorf("serve: <%s> is not in role set v%d and cannot be served", e.Name, RoleSetVersion)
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
	if w.ctx.Includes != nil {
		if _, err := fs.Stat(w.ctx.Includes, strings.ToLower(name)+".gooey"); err == nil {
			return "an Include"
		}
	}
	return ""
}
