package packs_test

import (
	"os"
	"testing"

	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	strhandlers "github.com/WonderForgeLabs/gooey/handlers/str"
	"github.com/WonderForgeLabs/gooey/markup"
)

// The parity page builds as written, with the native str and sets and its
// own <x:Property> declarations as its state. Its screen is checked by
// the player's load.TestTheParityPageRendersNatively and, through the
// WASM packs, by gooey-host's tests/parity.rs; this is the build in this
// module, the one that ships the page.
func TestTheParityPageBuilds(t *testing.T) {
	src, err := os.ReadFile("testdata/parity-page.gooey")
	if err != nil {
		t.Fatal(err)
	}
	decls, err := markup.Declarations(src)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{}
	for _, d := range decls {
		v, err := d.AbsentValue()
		if err != nil {
			t.Fatal(err)
		}
		values[d.Name] = v
	}
	markup.RegisterValues(strhandlers.URI, strhandlers.New())
	markup.RegisterValues(sethandlers.URI, sethandlers.New())
	t.Cleanup(func() {
		markup.RegisterValues(strhandlers.URI, nil)
		markup.RegisterValues(sethandlers.URI, nil)
	})
	if _, err := markup.Build(src, &markup.Context{Values: values}); err != nil {
		t.Fatal(err)
	}
}
