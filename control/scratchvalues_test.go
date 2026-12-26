package control

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// A <Validate> publishes its message in the binding context. For a document
// that does not land on the page, that is the app's own context changed by
// a call that says it changes nothing.

const publishes = `<TextBox Name="Box" Text="{{.Note}}"><Validate Required="true"/></TextBox>`

func contextOf(s *Service) (names []string, label any) {
	return slices.Sorted(maps.Keys(s.bind.Values)), s.bind.Values["Label"]
}

func swapped(t *testing.T) *Service {
	t.Helper()
	s := NewService(&swapHost{}, &markup.Context{
		Values: map[string]any{"Note": prop.NewSource(""), "Label": "the app's"},
		Components: map[string]markup.Builder{
			"Odd": func(markup.Element, *markup.Context) (gooey.Component, error) { panic("odd input") },
		},
	})
	if _, err := s.SwapMarkup(`<Gooey><VStack><Text Name="Head">{{.Label}}</Text></VStack></Gooey>`, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMarkupThatDoesNotLandLeavesTheAppsValues(t *testing.T) {
	reg := []Registration{{Name: "Fresh", Kind: KindString}}
	for name, call := range map[string]func(*Service) error{
		"a check": func(s *Service) error {
			valid, loadErr, _, err := s.Validate(`<Gooey>` + publishes + `</Gooey>`)
			if !valid {
				t.Errorf("the document is good: %s", loadErr)
			}
			return err
		},
		"a check, over a name the app has": func(s *Service) error {
			_, _, _, err := s.Validate(`<Gooey>` + strings.Replace(publishes, "Required", `Into=".Label" Required`, 1) + `</Gooey>`)
			return err
		},
		"a swap that fails": func(s *Service) error {
			if _, err := s.SwapMarkup(`<Gooey><VStack>`+publishes+`<Nope/></VStack></Gooey>`, reg); err == nil {
				t.Error("the swap did not fail")
			}
			return nil
		},
		"a patch that is refused": func(s *Service) error {
			if _, err := s.PatchMarkup("Head", `<Gooey>`+publishes+`</Gooey>`); err == nil {
				t.Error("the patch did not fail")
			}
			return nil
		},
		"a build that panics": func(s *Service) error {
			// What control.Bridge does with a panic: the app goes on.
			defer func() { _ = recover() }()
			_, err := s.SwapMarkup(`<Gooey><VStack>`+publishes+`<Odd/></VStack></Gooey>`, reg)
			return err
		},
	} {
		s := swapped(t)
		if err := call(s); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		names, label := contextOf(s)
		if !slices.Equal(names, []string{"Label", "Note"}) || label != "the app's" {
			t.Errorf("%s left the context with %v, and Label is %v", name, names, label)
		}
		if _, ok := s.bind.Named["Head"]; !ok {
			t.Errorf("%s lost the running page's names: %v", name, namesOf(s.bind.Named))
		}
	}
}

// What does land keeps its message, so that the next patch can show it.
func TestAPatchThatLandsPublishesItsMessage(t *testing.T) {
	s := swapped(t)
	if _, err := s.PatchMarkup("Head", `<Gooey><VStack Name="Head">`+publishes+`<Text Name="Msg">-</Text></VStack></Gooey>`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchMarkup("Msg", `<Gooey><Text Name="Msg">{{.NoteErr}}</Text></Gooey>`); err != nil {
		t.Errorf("the patch's message is not in the context: %v", err)
	}
}

// A fragment is a document, and what a document may hold before its one
// element is no part of the patch address: the element's Name is.
func TestAPatchIsAddressedByTheElementItPutsIn(t *testing.T) {
	for name, before := range map[string]string{
		"nothing":       ``,
		"resources":     `<Gooey.Resources><Resource Key="Pad" Type="int" Value="3"/></Gooey.Resources>`,
		"packages":      `<Gooey.Packages></Gooey.Packages>`,
		"a declaration": `<x:Property Name="Title" Type="string" Default="hi"/>`,
		"both": `<x:Property Name="Title" Type="string" Default="hi"/>` +
			`<Gooey.Resources><Resource Key="Pad" Type="int" Value="3"/></Gooey.Resources>`,
	} {
		s := swapped(t)
		patch := func(as string) error {
			_, err := s.PatchMarkup("Head", `<Gooey xmlns:x="`+markup.XNamespace+`">`+before+`<Text Name="`+as+`" Width="7">new</Text></Gooey>`)
			return err
		}
		if err := patch("Other"); err == nil || !strings.Contains(err.Error(), `is Name="Other"`) {
			t.Errorf("%s first, and an element of another name: %v", name, err)
		}
		gooey.LayoutOf(s.bind.Named["Head"]).Height = 2
		if err := patch("Head"); err != nil {
			t.Errorf("%s first: %v", name, err)
			continue
		}
		// What the element restates is read off the same element.
		if l := gooey.LayoutOf(s.bind.Named["Head"]); l.Width != 7 || l.Height != 2 {
			t.Errorf("%s first: the layout is %dx%d, want 7x2", name, l.Width, l.Height)
		}
	}
}
