package control

import (
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

type swapHost struct{ c *gooey.Composer }

func (h *swapHost) Post(fn func())            { fn() }
func (h *swapHost) Composer() *gooey.Composer { return h.c }
func (h *swapHost) Swap(w gooey.Component)    { h.c = gooey.NewComposer(w, 20, 6) }

// TestTheTreeSaysWhatARowsControlDeclares: a control in an item template
// has a declared surface in the snapshot, after a scroll and in a list
// that PatchMarkup put on the page.
func TestTheTreeSaysWhatARowsControlDeclares(t *testing.T) {
	items := prop.NewSource([]string{"a", "b", "c", "d", "e"})
	sel := prop.NewSource(0)
	bind := &markup.Context{
		Values: map[string]any{
			"Sel": sel,
			"Items": components.Items(items, func(s string) map[string]any {
				return map[string]any{"Title": s}
			}),
		},
		Includes: fstest.MapFS{
			"card.gooey": {Data: []byte(`<Gooey xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Title" Type="string"/><Text>{{.Title}}</Text></Gooey>`)},
			"list.gooey": {Data: []byte(`<Gooey xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Items" Type="any"/><x:Property Name="Sel" Type="int"/>
  <ItemsView Items="{{.Items}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate><Card Title="{{.Title}}"/></ItemsView.ItemTemplate>
  </ItemsView></Gooey>`)},
		},
	}
	h := &swapHost{}
	s := NewService(h, bind)
	if _, err := s.SwapMarkup(`<Gooey><VStack><List Name="L" Height="2" Items="{{.Items}}" Sel="{{.Sel}}"/></VStack></Gooey>`, nil); err != nil {
		t.Fatal(err)
	}
	check := func(when string, want ...string) {
		t.Helper()
		h.c.Frame()
		tree, err := s.Tree(0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		var walk func(*Node)
		walk = func(n *Node) {
			if n.Control == "card.gooey" {
				got = append(got, n.Declared[0].Value.Str)
			}
			for _, ch := range n.Children {
				walk(ch)
			}
		}
		walk(tree)
		if len(got) != len(want) {
			t.Fatalf("%s: the snapshot has the row controls %v, want %v", when, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: the snapshot has the row controls %v, want %v", when, got, want)
				break
			}
		}
		// The rows' controls and the list's own, and nothing departed.
		if n := len(bind.Declared); n != len(want)+1 {
			t.Errorf("%s: Declared has %d entries, want %d", when, n, len(want)+1)
		}
	}
	check("swapped in", "a", "b")
	sel.Set(4)
	check("scrolled", "d", "e")
	if _, err := s.PatchMarkup("L", `<Gooey><List Name="L" Height="3" Items="{{.Items}}" Sel="{{.Sel}}"/></Gooey>`); err != nil {
		t.Fatal(err)
	}
	check("patched", "c", "d", "e")
	sel.Set(0)
	check("scrolled after the patch", "a", "b", "c")
}
