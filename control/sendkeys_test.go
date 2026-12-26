package control

import (
	"errors"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// box is an element whose children a test can take away.
type box struct {
	leaf
	kids []gooey.Component
}

func (b *box) ChildComponents() []gooey.Component { return b.kids }

// typist is a page whose island, Mine, holds the focused TextBox. Its enter
// key runs onEnter.
func typist(t *testing.T, onEnter func(*Service)) (*Service, *box, *prop.Property[string]) {
	t.Helper()
	mine, text := &box{}, prop.NewSource("")
	var s *Service
	s = NewService(&swapHost{}, &markup.Context{
		Values: map[string]any{"Text": text, "Enter": gooey.Command(func() { onEnter(s) })},
		Components: map[string]markup.Builder{"Mine": func(e markup.Element, ctx *markup.Context) (gooey.Component, error) {
			kids, _, err := markup.BuildChildren(e, ctx)
			mine.kids = kids
			return mine, err
		}},
	})
	if _, err := s.SwapMarkup(`<Gooey><VStack><Mine Name="Mine"><TextBox Name="Box" Text="{{.Text}}"><KeyBinding Gesture="enter" Command="{{.Enter}}"/></TextBox></Mine></VStack></Gooey>`, nil); err != nil {
		t.Fatal(err)
	}
	s.grant = Island("Mine", "Text")
	if err := s.Focus("Box"); err != nil {
		t.Fatal(err)
	}
	return s, mine, text
}

// A key can run a command that takes the island away, or the element that has
// the focus out of the island, and leaves focus where it was. What follows it is refused, for the reason that stopped it.
func TestKeysAreRefusedOnceTheIslandIsNotTheOneFocusIsIn(t *testing.T) {
	for name, tc := range map[string]struct {
		enter func(*Service, *box)
		want  string
	}{
		"gone":            {func(s *Service, _ *box) { delete(s.bind.Named, "Mine") }, "names no element"},
		"another element": {func(s *Service, _ *box) { s.bind.Named["Mine"] = &leaf{} }, "outside this session's island"},
		"emptied":         {func(_ *Service, mine *box) { mine.kids = nil }, "outside this session's island"},
	} {
		var mine *box
		s, made, text := typist(t, func(s *Service) { tc.enter(s, mine) })
		mine = made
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
