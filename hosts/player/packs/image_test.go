package packs_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

const drawn = `<Image Name="im" Src="{{fx:F .Which}}" Cols="4" Rows="1"/>`

// encoded is a 2x2 PNG of one color, as a pack returns it.
func encoded(t *testing.T, c color.Color) packs.Value {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return packs.Value{Kind: packs.KindImage, Text: b.String()}
}

func drawing(t *testing.T, which *prop.Property[string]) *components.Image {
	t.Helper()
	return mustBuild(t, drawn, map[string]any{"Which": which}).ctx.Named["im"].(*components.Image)
}

// A pack's picture is the Image's, and follows its argument.
func TestAPackDrawsAPicture(t *testing.T) {
	h := typedHost(t, packs.KindImage, packs.KindText)
	pictures := map[string]packs.Value{"red": encoded(t, color.RGBA{R: 0xff, A: 0xff}), "blue": encoded(t, color.RGBA{B: 0xff, A: 0xff})}
	h.call = func(_, _ string, args []packs.Value) (packs.Value, error) { return pictures[args[0].Text], nil }
	which := prop.NewSource("red")
	im := drawing(t, which)
	if r, _, b, _ := im.Src.Get().At(0, 0).RGBA(); r != 0xffff || b != 0 {
		t.Errorf("the first picture is r %x b %x, want red", r, b)
	}
	which.Set("blue")
	if r, _, b, _ := im.Src.Get().At(0, 0).RGBA(); r != 0 || b != 0xffff {
		t.Errorf("the second picture is r %x b %x, want blue", r, b)
	}
}

// What is no picture draws the red cross, not an empty space, and the
// next good picture replaces it.
func TestAPictureThatFailsLooksBroken(t *testing.T) {
	good := encoded(t, color.White)
	for _, c := range []struct {
		name string
		v    packs.Value
		err  error
	}{
		{"text", said("hi"), nil},
		{"failure", packs.Value{}, &packs.Failure{Kind: packs.FailOutOfFuel}},
		{"junk", packs.Value{Kind: packs.KindImage, Text: "junk"}, nil},
		{"over the limit", packs.Value{Kind: packs.KindImage, Text: good.Text + strings.Repeat("x", 16<<20)}, nil},
	} {
		h := typedHost(t, packs.KindImage, packs.KindText)
		h.call = func(_, _ string, args []packs.Value) (packs.Value, error) {
			if args[0].Text == "good" {
				return good, nil
			}
			return c.v, c.err
		}
		which := prop.NewSource("")
		im := drawing(t, which)
		if b := im.Src.Get().Bounds(); b.Dx() != 64 || b.Dy() != 32 {
			t.Errorf("%s: a %v picture, want the cross", c.name, b)
		}
		which.Set("good")
		if b := im.Src.Get().Bounds(); b.Dx() != 2 {
			t.Errorf("%s: a %v picture after a good one, want 2x2", c.name, b)
		}
	}
}

func TestWhatCannotStandWhereAPictureGoes(t *testing.T) {
	typedHost(t, packs.KindInt, packs.KindText)
	if _, err := build(t, drawn, map[string]any{"Which": prop.NewSource("")}); err == nil || !strings.Contains(err.Error(), "F gives int, which is no picture") {
		t.Errorf("a function of numbers: %v", err)
	}
	mustRegister(t, &fakeHost{})
	if _, err := build(t, strings.Replace(drawn, "fx:F", "fx:Shout", 1), map[string]any{"Which": prop.NewSource("")}); err == nil || !strings.Contains(err.Error(), "Shout is an event function") {
		t.Errorf("an event function: %v", err)
	}
	markup.RegisterValues("test/text", markup.ValueFunc(func(*markup.Call) (*prop.Property[string], error) { return prop.NewSource(""), nil }))
	t.Cleanup(func() { markup.RegisterValues("test/text", nil) })
	_, err := markup.Build([]byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:up="test/text"><Image Src="{{up:Case}}" Cols="4" Rows="1"/></Gooey>`), &markup.Context{})
	if err == nil || !strings.Contains(err.Error(), "provides text only") {
		t.Errorf("a namespace of text: %v", err)
	}
}
