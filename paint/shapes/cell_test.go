package shapes

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"github.com/WonderForgeLabs/gooey/paint"
	"github.com/WonderForgeLabs/gooey/render"
)

// plainCell is cell as it was before it read Pix, kept as the reference
// the fast one must match exactly: every pixel through At, whatever the
// image type.
func plainCell(img image.Image, col, row int) (rune, render.Color, bool) {
	var sr, sg, sb, sa uint64
	x0, y0 := col*nominalCellW, row*nominalCellH
	for y := y0; y < y0+nominalCellH; y++ {
		for x := x0; x < x0+nominalCellW; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			sr, sg, sb, sa = sr+uint64(r), sg+uint64(g), sb+uint64(b), sa+uint64(a)
		}
	}
	if sa == 0 {
		return shades[0], render.Color{}, false
	}
	full := float64(nominalCellW) * float64(nominalCellH) * 0xffff
	// Coverage is mapped through a cube root, not linearly, and that is
	// the difference between a legible cell tier and a useless one.
	//
	// Line art is nearly all thin: a 1-pixel stroke across a 16-pixel
	// cell covers 6% of it, a 3-pixel stroke 19%, a 7-pixel stroke 44%.
	// Linearly into four buckets the first two both round to the
	// lightest shade and the strokes page — the page whose entire
	// subject is stroke thickness — comes out as three identical rows.
	// Measured with a cube root they are ▒, ▓ and █.
	//
	// The floor of one bucket is the other half: any ink at all has to
	// be at least the lightest shade, or a hairline disappears entirely
	// and the tier silently loses the art it is most needed for.
	idx := int(math.Cbrt(float64(sa)/full)*float64(len(shades)-1)) + 1
	if idx >= len(shades) {
		idx = len(shades) - 1
	}
	ink := paint.FromColor(color.RGBA{
		R: uint8(255 * float64(sr) / float64(sa)),
		G: uint8(255 * float64(sg) / float64(sa)),
		B: uint8(255 * float64(sb) / float64(sa)),
		A: 0xff,
	})
	return shades[idx], ink, true
}

// TestCellReadsTheSameSumsAsAt compares cell with plainCell on every
// cell of real figure rasters: an anti-aliased stroke and a gradient, so
// partial alpha and many colours, at both tiers' raster settings. It
// also feeds the shapes the fast path must hand back to At: an
// *image.NRGBA, an *image.RGBA whose bounds do not start at the origin,
// and a grid that runs past the picture's edge.
func TestCellReadsTheSameSumsAsAt(t *testing.T) {
	const cols, rows = 20, 6
	var imgs []image.Image
	for _, body := range []string{
		`<Figure><Ellipse Stroke="#6c9cff" StrokeThickness="3"/></Figure>`,
		`<Figure><Rectangle Rect="0,0,1,1"><Rectangle.Fill><LinearGradientBrush StartPoint="0,0" EndPoint="1,0" Fallback="#7ad3a0"><GradientStop Color="#ff0000" Offset="0"/><GradientStop Color="#0000ff" Offset="1"/></LinearGradientBrush></Rectangle.Fill></Rectangle></Figure>`,
	} {
		for _, flat := range []bool{true, false} {
			r, err := buildPage(t, body).(*Figure).raster(cols, rows, nominalCellW, nominalCellH, flat)
			if err != nil {
				t.Fatal(err)
			}
			rgba, ok := r.img.(*image.RGBA)
			if !ok {
				t.Fatalf("the raster is a %T; this test exists for the *image.RGBA path", r.img)
			}
			nrgba := image.NewNRGBA(rgba.Rect)
			draw.Draw(nrgba, nrgba.Rect, rgba, rgba.Rect.Min, draw.Src)
			imgs = append(imgs, rgba, nrgba,
				rgba.SubImage(image.Rect(5, 9, cols*nominalCellW-3, rows*nominalCellH-2)))
		}
	}
	for i, img := range imgs {
		for row := 0; row < rows+1; row++ {
			for col := 0; col < cols+1; col++ {
				r1, c1, ok1 := cell(img, col, row)
				r2, c2, ok2 := plainCell(img, col, row)
				if r1 != r2 || c1 != c2 || ok1 != ok2 {
					t.Fatalf("image %d (%T), cell (%d,%d): cell = %q %+v %v, plainCell = %q %+v %v",
						i, img, col, row, r1, c1, ok1, r2, c2, ok2)
				}
			}
		}
	}
}

// BenchmarkCellTier80x24 is one cell-tier paint of an 80x24 figure: the
// coverage and colour of every cell of its raster.
func BenchmarkCellTier80x24(b *testing.B) {
	r, err := buildPage(b, `<Figure><Ellipse Stroke="#6c9cff" StrokeThickness="3"/></Figure>`).(*Figure).raster(80, 24, nominalCellW, nominalCellH, true)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for row := 0; row < 24; row++ {
			for col := 0; col < 80; col++ {
				cell(r.img, col, row)
			}
		}
	}
}
