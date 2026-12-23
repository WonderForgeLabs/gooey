package packs_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// picture is a 2×2 PNG of one colour.
func picture(t *testing.T, c color.Color) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

const picturePage = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="test/pictures">
  <Gooey.Packages><Package Id="test/pictures" Mode="wasm" Source="p.wasm" Digest="sha256:1111111111111111111111111111111111111111111111111111111111111111"/></Gooey.Packages>
  <Image Name="im" Src="{{fx:Draw .Which}}" Cols="4" Rows="2"/>
</Gooey>`

func pictureHost(call func(which string) (packs.Value, error)) *fakeHost {
	return &fakeHost{
		load: func(string, string, string) ([]packs.Function, error) {
			return []packs.Function{{Name: "Draw", Positions: packs.ValuePosition}, {Name: "Press", Positions: packs.EventPosition}}, nil
		},
		call: func(_, _ string, args []packs.Value) (packs.Value, error) { return call(args[0].Text) },
	}
}

func buildPicture(t *testing.T, h packs.Host, page string, which *prop.Property[string]) (*components.Image, error) {
	t.Helper()
	pkgs, err := markup.Packages([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := packs.Register(h, ".", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(packs.Forget)
	ctx := &markup.Context{Values: map[string]any{"Which": which}, LoadedPackages: loaded, Named: map[string]gooey.Component{}}
	if _, err := markup.Build([]byte(page), ctx); err != nil {
		return nil, err
	}
	return ctx.Named["im"].(*components.Image), nil
}

// A pack's picture is the Image's, and follows its argument.
func TestAPackDrawsAPicture(t *testing.T) {
	red, blue := picture(t, color.RGBA{R: 0xff, A: 0xff}), picture(t, color.RGBA{B: 0xff, A: 0xff})
	which := prop.NewSource("red")
	im, err := buildPicture(t, pictureHost(func(w string) (packs.Value, error) {
		if w == "red" {
			return packs.Value{Kind: packs.KindImage, Image: red}, nil
		}
		return packs.Value{Kind: packs.KindImage, Image: blue}, nil
	}), picturePage, which)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, b, _ := im.Src.Get().At(0, 0).RGBA(); r != 0xffff || b != 0 {
		t.Errorf("the first picture is r %x b %x, want red", r, b)
	}
	which.Set("blue")
	if r, _, b, _ := im.Src.Get().At(0, 0).RGBA(); r != 0 || b != 0xffff {
		t.Errorf("the second picture is r %x b %x, want blue", r, b)
	}
}

// Text, a failure and bytes that are no picture all draw the red cross,
// not an empty space.
func TestAPictureThatFailsLooksBroken(t *testing.T) {
	for name, v := range map[string]func() (packs.Value, error){
		"text":    func() (packs.Value, error) { return packs.Value{Kind: packs.KindText, Text: "hi"}, nil },
		"failure": func() (packs.Value, error) { return packs.Value{}, &packs.Failure{Kind: packs.FailOutOfFuel} },
		"junk":    func() (packs.Value, error) { return packs.Value{Kind: packs.KindImage, Image: "junk"}, nil },
		"huge": func() (packs.Value, error) {
			return packs.Value{Kind: packs.KindImage, Image: strings.Repeat("x", 1<<20+1)}, nil
		},
	} {
		im, err := buildPicture(t, pictureHost(func(string) (packs.Value, error) { return v() }), picturePage, prop.NewSource(""))
		if err != nil {
			t.Fatal(err)
		}
		img := im.Src.Get()
		if img == nil {
			t.Errorf("%s: no picture at all", name)
			continue
		}
		if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
			t.Errorf("%s: a %v picture, want the cross", name, b)
		}
	}
}

func TestWhatCannotStandWhereAPictureGoes(t *testing.T) {
	h := pictureHost(func(string) (packs.Value, error) { return packs.Value{}, nil })
	_, err := buildPicture(t, h, strings.Replace(picturePage, "fx:Draw", "fx:Press", 1), prop.NewSource(""))
	if err == nil || !strings.Contains(err.Error(), "Press is an event function") {
		t.Errorf("an event function: %v", err)
	}
	page := strings.Replace(strings.Replace(picturePage, `xmlns:fx=`, `xmlns:up="test/text" xmlns:fx=`, 1), "fx:Draw", "up:Case", 1)
	markup.RegisterValues("test/text", markup.ValueFunc(func(c *markup.Call) (*prop.Property[string], error) { return prop.NewSource(""), nil }))
	t.Cleanup(func() { markup.RegisterValues("test/text", nil) })
	if _, err := buildPicture(t, h, page, prop.NewSource("")); err == nil || !strings.Contains(err.Error(), "provides text only") {
		t.Errorf("a namespace of text: %v", err)
	}
}
