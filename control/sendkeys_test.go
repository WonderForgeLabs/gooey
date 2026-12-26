package control

import (
	"errors"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// countedBox counts the walks over its child.
type countedBox struct {
	leaf
	kids  []gooey.Component
	walks int
}

func (b *countedBox) ChildComponents() []gooey.Component { b.walks++; return b.kids }

// typist is a page whose island, Mine, holds the focused TextBox. Its enter
// key runs onEnter.
func typist(t *testing.T, onEnter func(*Service)) (*Service, *countedBox, *prop.Property[string]) {
	t.Helper()
	box, text := &countedBox{}, prop.NewSource("")
	var s *Service
	s = NewService(&swapHost{}, &markup.Context{
		Values: map[string]any{"Text": text, "Enter": gooey.Command(func() { onEnter(s) })},
		Components: map[string]markup.Builder{"Counted": func(e markup.Element, ctx *markup.Context) (gooey.Component, error) {
			kids, _, err := markup.BuildChildren(e, ctx)
			box.kids = kids
			return box, err
		}},
	})
	if _, err := s.SwapMarkup(`<Gooey><VStack><Counted Name="Mine"><TextBox Name="Box" Text="{{.Text}}"><KeyBinding Gesture="enter" Command="{{.Enter}}"/></TextBox></Counted></VStack></Gooey>`, nil); err != nil {
		t.Fatal(err)
	}
	s.grant = Island("Mine", "Text")
	if err := s.Focus("Box"); err != nil {
		t.Fatal(err)
	}
	return s, box, text
}

// The island is walked for the first key, and not again while focus stays:
// a guest that types a paragraph would walk its whole subtree a rune.
func TestKeysThatDoNotMoveFocusWalkTheIslandOnce(t *testing.T) {
	s, box, text := typist(t, nil)
	walks := func(keys string) int {
		box.walks = 0
		if _, err := s.SendKeys(keys, nil); err != nil {
			t.Fatal(err)
		}
		return box.walks
	}
	one, many := walks("a"), walks(strings.Repeat("b", 50))
	if one == 0 || many != one {
		t.Errorf("one key walked the island %d times, and 50 keys %d times; want the same, and not 0", one, many)
	}
	if got := len(text.Get()); got != 51 {
		t.Errorf("%d keys were typed, want 51", got)
	}
}

// A key can run a command that takes the island away and leaves focus where
// it was. What follows it is refused, for the reason that stopped it.
func TestKeysAreRefusedOnceTheIslandIsNotTheOneFocusIsIn(t *testing.T) {
	for name, tc := range map[string]struct {
		enter func(*Service)
		want  string
	}{
		"gone":            {func(s *Service) { delete(s.bind.Named, "Mine") }, "names no element"},
		"another element": {func(s *Service) { s.bind.Named["Mine"] = &leaf{} }, "outside this session's island"},
	} {
		s, _, text := typist(t, tc.enter)
		_, err := s.SendKeys("a", []string{"enter", "b"})
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Msg, "the first 2 of 3 keys were sent") || !strings.Contains(e.Msg, tc.want) {
			t.Errorf("%s: the error is %v, want one that counts the keys and says %q", name, err, tc.want)
			continue
		}
		if first := s.mayType(s.host.Composer()); first == nil || e.Kind != first.Kind {
			t.Errorf("%s: the kind is %v, and its cause is %+v", name, e.Kind, first)
		}
		if text.Get() != "a" {
			t.Errorf("%s: %q was typed, want only the key before", name, text.Get())
		}
	}
}
