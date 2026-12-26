package svg

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/imaging"
)

// fixture is a red square filling the left half of a 20×10 viewBox.
const fixture = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10">
  <rect x="0" y="0" width="10" height="10" fill="#ff0000"/>
</svg>`

func TestDecodeRegistersIntoTheImagingRegistry(t *testing.T) {
	img, err := imaging.Decode(strings.NewReader(fixture), "fixture.svg")
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != 20 || b.Dy() != 10 {
		t.Fatalf("rasterized to %v, want the 20×10 intrinsic size", b)
	}
	r, _, _, a := img.At(5, 5).RGBA()
	if a == 0 || r < 0x8000 {
		t.Fatalf("left half is %v, want red", color.RGBAModel.Convert(img.At(5, 5)))
	}
	_, _, _, a = img.At(15, 5).RGBA()
	if a != 0 {
		t.Fatalf("right half is painted (alpha %d), want transparent", a)
	}
}

func TestOversizedDocumentIsCappedPreservingAspect(t *testing.T) {
	huge := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4096 2048"><rect width="4096" height="2048" fill="#00ff00"/></svg>`
	img, err := imaging.Decode(strings.NewReader(huge), "huge.svg")
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != 1024 || b.Dy() != 512 {
		t.Fatalf("rasterized to %v, want 1024×512 (capped, aspect kept)", b)
	}
}

// A viewBox names its own origin, and a scaled document starts there: the
// corner of the viewBox is the corner of the picture, at any scale.
func TestViewBoxOriginIsScaledWithTheDocument(t *testing.T) {
	// A red square in the left half of the viewBox, as in fixture.
	const small = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 10 20 10"><rect x="10" y="10" width="10" height="10" fill="#ff0000"/></svg>`
	const large = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="1024 1024 4096 2048"><rect x="1024" y="1024" width="2048" height="2048" fill="#ff0000"/></svg>`

	enlarged, err := RasterizeAt(strings.NewReader(small), 80, 40)
	if err != nil {
		t.Fatal(err)
	}
	capped, err := imaging.Decode(strings.NewReader(large), "large.svg")
	if err != nil {
		t.Fatal(err)
	}
	for name, img := range map[string]image.Image{"RasterizeAt": enlarged, "Decode": capped} {
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		// Both sides of each edge of the square: the picture's own corners and
		// the middle, where the square ends.
		for _, p := range []struct {
			x, y int
			red  bool
		}{
			{1, 1, true}, {1, h - 2, true}, {w/2 - 2, 1, true}, {w/2 - 2, h - 2, true},
			{w/2 + 1, 1, false}, {w/2 + 1, h - 2, false}, {w - 2, h - 2, false},
		} {
			r, _, _, a := img.At(p.x, p.y).RGBA()
			if red := a != 0 && r >= 0x8000; red != p.red {
				t.Errorf("%s, %d×%d: red at (%d,%d) is %v, want %v", name, w, h, p.x, p.y, red, p.red)
			}
		}
	}
}

func TestNoIntrinsicSizeIsAnError(t *testing.T) {
	bare := `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`
	if _, err := imaging.Decode(strings.NewReader(bare), "bare.svg"); err == nil {
		t.Fatal("an unsizable document decoded")
	}
}

func TestMatchDoesNotClaimOtherXML(t *testing.T) {
	if match([]byte(`<?xml version="1.0"?><Gooey><Text>hi</Text></Gooey>`)) {
		t.Fatal("match claimed a non-SVG XML document")
	}
	if !match([]byte("\xef\xbb\xbf  <!-- logo -->\n<svg viewBox=\"0 0 4 4\"/>")) {
		t.Fatal("match rejected an SVG behind a BOM and a comment")
	}
}
