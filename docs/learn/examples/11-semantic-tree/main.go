// Tutorial 11: the semantic tree — what each component is for, read from
// the control plane without drawing a single cell.
//
//	cd docs/learn/examples/11-semantic-tree && go run .
//
// Walkthrough: docs/learn/11-semantic-tree.md
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

const page = `<Gooey xmlns="wonderforge.io/gooey/2026">
  <VStack Gap="1">
    <Text>Newsletter</Text>
    <Checkbox Label="Subscribe" Checked="{{.On}}"/>
    <Button Content="Save"/>
    <ProgressBar Label="Upload" Value="{{.Percent}}"/>
  </VStack>
</Gooey>`

// host is the smallest control.Host: a snapshot needs a composition and
// nothing else, so no terminal is involved.
type host struct{ c *gooey.Composer }

func (h host) Post(fn func())            { fn() }
func (h host) Composer() *gooey.Composer { return h.c }
func (h host) Swap(gooey.Component)      {}

func main() {
	ctx := &markup.Context{Values: map[string]any{
		"On":      prop.NewSource(true),
		"Percent": prop.NewSource(40),
	}}
	root, err := markup.Build([]byte(page), ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	svc := control.NewService(host{gooey.NewComposer(root, 40, 10)}, ctx)
	tree, err := svc.Tree(0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	print(tree, 0)
}

// print writes one line per node that has a role: the role, the accessible
// name, the value, and every state flag that is set.
func print(n *control.Node, depth int) {
	if n.Role != "" {
		fmt.Printf("%s%s %q%s%s\n", strings.Repeat("  ", depth), n.Role, n.AccessibleName,
			value(n.SemanticValue), states(n.States))
	}
	for _, c := range n.Children {
		print(c, depth+1)
	}
}

func value(v control.Value) string {
	switch v.Kind {
	case control.KindString:
		return fmt.Sprintf(" value=%q", v.Str)
	case control.KindInt:
		return fmt.Sprintf(" value=%d", v.Int)
	case control.KindBool:
		return fmt.Sprintf(" value=%t", v.Bool)
	case control.KindFloat:
		return fmt.Sprintf(" value=%g", v.Float)
	case control.KindAny:
		return " value=" + string(v.JSON)
	}
	return ""
}

func states(s gooey.States) string {
	var out []string
	for _, f := range []struct {
		name string
		on   bool
	}{{"disabled", s.Disabled}, {"checked", s.Checked}, {"selected", s.Selected}, {"busy", s.Busy}} {
		if f.on {
			out = append(out, f.name)
		}
	}
	if s.Invalid != "" {
		out = append(out, "invalid: "+s.Invalid)
	}
	if len(out) == 0 {
		return ""
	}
	return " [" + strings.Join(out, ", ") + "]"
}
