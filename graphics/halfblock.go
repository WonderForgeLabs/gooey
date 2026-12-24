package graphics

import (
	"image"

	"github.com/WonderForgeLabs/gooey/render"
)

// DrawHalfblock is the universal fallback: it degrades pixel content
// into the cell plane itself — each cell becomes '▀' with the top pixel
// as foreground and the bottom pixel as background (2 px per cell).
// This is why the fallback is not an Encoder: nothing is emitted beside
// the cells; the image simply becomes cells.
//
// # Alpha is DISCARDED here, and the sixel encoder un-premultiplies — on purpose
//
// Both formats are opaque, so both have to answer for a translucent
// pixel, and they give opposite answers because they can paint different
// things. Sixel can decline to write a pixel, so a fringe pixel it does
// keep is the icon itself and gets its own colour back. A cell always has
// a foreground and a background; there is no "leave it", so a fringe
// pixel here is a BLEND and the premultiplied channels straight out of
// RGBA() are exactly that blend against black. Un-premultiplying them
// would brighten every soft edge to full strength and ring the image in a
// halo — which is why the discarded alpha below is a decision rather than
// an oversight, and why it survived Scale becoming a resampling filter
// even though that manufactures far more partial alpha than it used to.
//
// A prose argument is not a guard, and the sixel side of this asymmetry
// has tests where this had none — which is the shape that invites someone
// to "fix" the inconsistency in the wrong direction. It is pinned now by
// TestATranslucentPixelIsPaintedAsItsBlendAgainstBlackNotItsOwnColour, the
// mirror of sixel_test.go's
// TestAKeptPixelIsDeclaredAtItsOwnColourNotItsPremultipliedOne.
func DrawHalfblock(b *render.Buffer, img image.Image, col, row, cols, rows int) {
	// A picture already at the target size is read as it is, the same
	// rule as Sixel.Encode's: Scale would resample it onto itself, a
	// bilinear pass and a full copy that change nothing
	// (TestScaleIsExactAtOneToOne). It is read relative to its own
	// bounds, which need not start at the origin.
	px, ok := img.(*image.RGBA)
	if !ok || px.Rect.Dx() != cols || px.Rect.Dy() != rows*2 {
		px = Scale(img, cols, rows*2)
	}
	x0, y0 := px.Rect.Min.X, px.Rect.Min.Y
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			tr, tg, tb, _ := px.At(x0+x, y0+y*2).RGBA()
			br, bg, bb, _ := px.At(x0+x, y0+y*2+1).RGBA()
			b.Set(col+x, row+y, '▀', render.Style{
				Fg: render.RGB(uint8(tr>>8), uint8(tg>>8), uint8(tb>>8)),
				Bg: render.RGB(uint8(br>>8), uint8(bg>>8), uint8(bb>>8)),
			})
		}
	}
}
