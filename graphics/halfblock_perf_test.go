package graphics

import (
	"image"
	"image/draw"
	"testing"

	"github.com/WonderForgeLabs/gooey/render"
)

// plainDrawHalfblock is DrawHalfblock as it was before it read an
// exact-size picture as it is, kept as the reference: every picture
// through Scale, whatever its size.
func plainDrawHalfblock(b *render.Buffer, img image.Image, col, row, cols, rows int) {
	px := Scale(img, cols, rows*2)
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			tr, tg, tb, _ := px.At(x, y*2).RGBA()
			br, bg, bb, _ := px.At(x, y*2+1).RGBA()
			b.Set(col+x, row+y, '▀', render.Style{
				Fg: render.RGB(uint8(tr>>8), uint8(tg>>8), uint8(tb>>8)),
				Bg: render.RGB(uint8(br>>8), uint8(bg>>8), uint8(bb>>8)),
			})
		}
	}
}

// TestDrawHalfblockMatchesThePlainOne holds DrawHalfblock to the plain
// version cell for cell: an exact-size picture (the skipped Scale), the
// same picture with bounds that do not start at the origin, one with
// translucent pixels, an exact-size *image.NRGBA (not skipped), and a
// size that still has to be scaled.
func TestDrawHalfblockMatchesThePlainOne(t *testing.T) {
	const cols, rows = 30, 9
	exact := chromePanel(cols, rows*2)

	offset := image.NewRGBA(image.Rect(7, 5, 7+cols, 5+rows*2))
	copy(offset.Pix, exact.Pix)

	translucent := chromePanel(cols, rows*2)
	for i := 3; i < len(translucent.Pix); i += 4 * 3 {
		translucent.Pix[i] /= 2
		for c := 1; c <= 3; c++ {
			translucent.Pix[i-c] /= 2
		}
	}

	nrgba := image.NewNRGBA(exact.Rect)
	draw.Draw(nrgba, nrgba.Rect, exact, image.Point{}, draw.Src)

	for name, img := range map[string]image.Image{
		"exact":       exact,
		"offset":      offset,
		"translucent": translucent,
		"nrgba":       nrgba,
		"scaled":      chromePanel(cols*3+1, rows*5),
		"empty":       image.NewRGBA(image.Rect(0, 0, 0, 0)),
	} {
		t.Run(name, func(t *testing.T) {
			got, want := render.NewBuffer(cols+4, rows+2), render.NewBuffer(cols+4, rows+2)
			DrawHalfblock(got, img, 2, 1, cols, rows)
			plainDrawHalfblock(want, img, 2, 1, cols, rows)
			for i := range got.Cells {
				if got.Cells[i] != want.Cells[i] {
					t.Fatalf("cell (%d,%d) is %+v, the plain version painted %+v",
						i%got.W, i/got.W, got.Cells[i], want.Cells[i])
				}
			}
		})
	}
}

// BenchmarkHalfblockExactSize is a full-screen picture already at its
// half-block size: 147x41 cells, 147x82 px.
func BenchmarkHalfblockExactSize(b *testing.B) {
	img := chromePanel(147, 82)
	buf := render.NewBuffer(147, 41)
	b.ReportAllocs()
	for b.Loop() {
		DrawHalfblock(buf, img, 0, 0, 147, 41)
	}
}
