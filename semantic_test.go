package gooey

import "testing"

type semProbe struct{ Base }

func (*semProbe) Measure(avail Size) Size { return Size{} }
func (*semProbe) Render(f *Frame)         {}
func (*semProbe) Semantics() Semantics {
	return Semantics{Role: RoleButton, Name: "go", States: States{Busy: true}}
}

type semPlain struct{ Base }

func (*semPlain) Measure(avail Size) Size { return Size{} }
func (*semPlain) Render(f *Frame)         {}

func TestSemanticsOfPlainComponentIsNone(t *testing.T) {
	got := SemanticsOf(&semPlain{})
	if got.Role != RoleNone || got.Name != "" || got.Hints != nil {
		t.Fatalf("plain component: %+v", got)
	}
}

func TestSemanticsOfUsesTheInterface(t *testing.T) {
	got := SemanticsOf(&semProbe{})
	if got.Role != RoleButton || got.Name != "go" || !got.States.Busy {
		t.Fatalf("probe: %+v", got)
	}
}
