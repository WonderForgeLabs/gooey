package control

import (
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
