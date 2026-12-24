package control

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

type composerHost struct {
	nopHost
	c *gooey.Composer
}

func (h composerHost) Composer() *gooey.Composer { return h.c }

func TestTreeCarriesSemantics(t *testing.T) {
	root := &components.VStack{Children: []gooey.Component{
		&components.Button{Content: components.Str("Save")},
		&components.Checkbox{Label: components.Str("Agree"), Checked: prop.NewSource(true)},
		&components.Text{Content: components.Str("hello")},
		&components.Image{Ref: components.Str("photo.png")},
	}}
	svc := NewService(composerHost{c: gooey.NewComposer(root, 40, 10)}, &markup.Context{})
	n, err := svc.Tree(0)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if n.Role != "stack" {
		t.Errorf("root role = %q, want stack", n.Role)
	}
	if len(n.Children) != 4 {
		t.Fatalf("children = %d", len(n.Children))
	}
	btn, chk, txt, img := n.Children[0], n.Children[1], n.Children[2], n.Children[3]
	if btn.Role != "button" || btn.AccessibleName != "Save" {
		t.Errorf("button = %q %q", btn.Role, btn.AccessibleName)
	}
	if chk.Role != "check" || chk.AccessibleName != "Agree" || !chk.States.Checked {
		t.Errorf("checkbox = %q %q checked=%v", chk.Role, chk.AccessibleName, chk.States.Checked)
	}
	if chk.SemanticValue.Kind != KindBool || !chk.SemanticValue.Bool {
		t.Errorf("checkbox semantic value = %+v", chk.SemanticValue)
	}
	if btn.SemanticValue.Kind != KindUnspecified {
		t.Errorf("a button has no semantic value, got %+v", btn.SemanticValue)
	}
	if txt.Role != "text" || txt.AccessibleName != "hello" {
		t.Errorf("text = %q %q", txt.Role, txt.AccessibleName)
	}
	if img.SemanticValue.Kind != KindAny ||
		string(img.SemanticValue.JSON) != `{"mediaType":"image/png","name":"photo.png"}` {
		t.Errorf("image semantic value = %+v", img.SemanticValue)
	}
}

// The plain screen is what an agent reads, so it holds the text and not the
// buffer's continuation markers (#516). An island is cut out of the page, so a
// wide glyph on its edge is a blank, in both forms.
func TestScreenReadsWideGlyphs(t *testing.T) {
	island := &components.Text{Content: components.Str("界 e\u0301x")}
	root := &components.HStack{Children: []gooey.Component{
		&components.Text{Content: components.Str("世|")}, island,
	}}
	c := gooey.NewComposer(root, 12, 2)
	c.Frame()
	host := composerHost{c: c}
	bind := &markup.Context{Named: map[string]gooey.Component{"Isle": island}}

	if got, err := NewService(host, bind).Screen(false); err != nil || got != "世|界 e\u0301x\n" {
		t.Errorf("the page reads %q, %v", got, err)
	}
	guest := NewScopedService(host, bind, Island("Isle"))
	if got, err := guest.Screen(false); err != nil || strings.TrimRight(got, "\n") != "界 e\u0301x" {
		t.Errorf("the island reads %q, %v", got, err)
	}
	if got, err := guest.Screen(true); err != nil || !strings.Contains(got, "界 e\u0301x") {
		t.Errorf("the styled island reads %q, %v", got, err)
	}

	for _, tc := range []struct {
		r    gooey.Rect
		want string
	}{
		{gooey.Rect{X: 1, W: 3, H: 1}, " |"},
		{gooey.Rect{X: -1, W: 4, H: 1}, " 世|"},
		{gooey.Rect{X: 10, Y: 1, W: 4, H: 2}, "\n"},
		{gooey.Rect{W: -1, H: 1}, ""},
	} {
		if got := plainText(cropped(c.Cells(), tc.r)); got != tc.want {
			t.Errorf("the crop %+v reads %q, want %q", tc.r, got, tc.want)
		}
	}
}
