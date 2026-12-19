package serve

import (
	"fmt"

	"github.com/WonderForgeLabs/gooey/markup"
)

// terminalOnly are the elements with no role. A role-set client cannot
// draw them, so served markup may not use them.
var terminalOnly = map[string]bool{
	"Canvas": true, "KeyBinding": true, "MenuBar": true, "Companion": true,
	"FileWatcher": true, "ColorPicker": true, "Sparkline": true,
	"ToastHost": true, "Tooltip": true, "AdornmentLayer": true,
	"DragGhost": true, "StatusBar": true, "ButtonBar": true,
	"TypeAhead": true, "Timer": true,
}

// Validate refuses markup a role-set client cannot draw. It reads the
// document's elements as written, refuses a terminal-only element, and for
// KindNotification also refuses a document that is not a notification: one
// or two Text (title, then body), at most one Image, at most one
// ProgressBar and at most three Button, inside optional VStack or HStack
// wrappers. It then builds the document with ctx, so a binding the context
// does not hold is the markup package's own load error.
func Validate(src []byte, kind Kind, ctx *markup.Context) error {
	root, err := markup.Parse(src)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	if err := walk(root, kind, counts); err != nil {
		return err
	}
	if kind == KindNotification {
		for _, r := range []struct {
			el  string
			max int
		}{{"Text", 2}, {"Image", 1}, {"ProgressBar", 1}, {"Button", 3}} {
			if counts[r.el] > r.max {
				return fmt.Errorf("serve: a notification holds at most %d <%s>, the document has %d", r.max, r.el, counts[r.el])
			}
		}
		if counts["Text"] == 0 {
			return fmt.Errorf("serve: a notification needs a title <Text>")
		}
	}
	_, err = markup.Build(src, ctx)
	return err
}

func walk(e markup.Element, kind Kind, counts map[string]int) error {
	if e.Space != markup.XNamespace && e.Name != "Gooey" {
		if err := checkElement(e, kind, counts); err != nil {
			return err
		}
	}
	for _, c := range e.Children {
		if err := walk(c, kind, counts); err != nil {
			return err
		}
	}
	for _, c := range e.Props {
		// A property element's own name (ItemsView.ItemTemplate) is not a
		// component; only what it holds is.
		for _, k := range c.Children {
			if err := walk(k, kind, counts); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkElement(e markup.Element, kind Kind, counts map[string]int) error {
	if terminalOnly[e.Name] {
		return fmt.Errorf("serve: <%s> has no role in role set v%d and cannot be served", e.Name, RoleSetVersion)
	}
	if _, ok := e.Attrs["Tooltip"]; ok {
		return fmt.Errorf("serve: the Tooltip attribute on <%s> has no role in role set v%d and cannot be served", e.Name, RoleSetVersion)
	}
	if kind != KindNotification {
		return nil
	}
	switch e.Name {
	case "Text", "Image", "ProgressBar", "Button":
		counts[e.Name]++
	case "VStack", "HStack":
	default:
		return fmt.Errorf("serve: <%s> is not allowed in a notification: only Text, Image, ProgressBar and Button, in VStack or HStack", e.Name)
	}
	return nil
}
