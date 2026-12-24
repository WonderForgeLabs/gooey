package graphics

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

// chromePanel is the picture a pixel-mode UI hands the encoder every time
// a panel repaints: already at the placement's exact pixel size, a flat
// background, a few flat fills and one anti-aliased ring, so a few dozen
// colours and long runs of each.
func chromePanel(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{0x0b, 0x0e, 0x11, 0xff}
	panel := color.RGBA{0x1a, 0x1f, 0x26, 0xff}
	amber := color.RGBA{0xe8, 0xa3, 0x3d, 0xff}
	cx, cy := float64(w)/2, float64(h)/2
	r := math.Min(cx, cy) * 0.8
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if x > w/10 && x < w-w/10 && y > h/10 && y < h-h/10 {
				c = panel
			}
			// Coverage of a 24 px ring, anti-aliased over one pixel.
			d := math.Abs(math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - r)
			if cov := math.Max(0, math.Min(1, 12.5-d)); cov > 0 {
				c = color.RGBA{
					R: uint8(float64(c.R)*(1-cov) + float64(amber.R)*cov),
					G: uint8(float64(c.G)*(1-cov) + float64(amber.G)*cov),
					B: uint8(float64(c.B)*(1-cov) + float64(amber.B)*cov),
					A: 0xff,
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// plainSixel is the encoder as it was before it was made fast, kept as
// the reference the fast one must match byte for byte: every pixel read
// through At, its colour converted and counted one pixel at a time, and
// every band walked once per register. It shares only the colour helpers
// and the palette builder, which the speed-up did not touch.
func plainSixel(img image.Image, cols, rows, cellW, cellH int) []byte {
	pxW, pxH := cols*cellW, rows*cellH
	rgba := Scale(img, pxW, pxH)
	keys := make([]int32, pxW*pxH)
	opaque := make([]bool, pxW*pxH)
	counts := map[int32]int{}
	for y := 0; y < pxH; y++ {
		for x := 0; x < pxW; x++ {
			r, g, b, a := rgba.At(x, y).RGBA()
			if a < 0x8000 {
				continue
			}
			i := y*pxW + x
			opaque[i] = true
			k := packSixel(to100(unpremul(r, a)), to100(unpremul(g, a)), to100(unpremul(b, a)))
			keys[i] = k
			counts[k]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	palette, index := buildPalette(counts)
	idx := make([]uint8, len(keys))
	for i, k := range keys {
		if opaque[i] {
			idx[i] = index[k]
		}
	}
	buf := []byte("\x1bP0;1;0q")
	buf = append(buf, fmt.Sprintf("\"1;1;%d;%d", pxW, pxH)...)
	for i, c := range palette {
		r, g, b := unpackSixel(c)
		buf = append(buf, fmt.Sprintf("#%d;2;%d;%d;%d", i, r, g, b)...)
	}
	line := make([]byte, pxW)
	for y0 := 0; y0 < pxH; y0 += 6 {
		if y0 > 0 {
			buf = append(buf, '-')
		}
		first := true
		for reg := 0; reg < len(palette); reg++ {
			any := false
			for x := 0; x < pxW; x++ {
				var bits byte
				for dy := 0; dy < 6 && y0+dy < pxH; dy++ {
					if i := (y0+dy)*pxW + x; opaque[i] && int(idx[i]) == reg {
						bits |= 1 << dy
					}
				}
				line[x] = bits
				if bits != 0 {
					any = true
				}
			}
			if !any {
				continue
			}
			if !first {
				buf = append(buf, '$')
			}
			first = false
			buf = append(buf, fmt.Sprintf("#%d", reg)...)
			for i := 0; i < len(line); {
				j := i
				for j < len(line) && line[j] == line[i] {
					j++
				}
				n, ch := j-i, byte(0x3F+line[i])
				if n > 3 {
					buf = append(buf, fmt.Sprintf("!%d%c", n, ch)...)
				} else {
					for k := 0; k < n; k++ {
						buf = append(buf, ch)
					}
				}
				i = j
			}
		}
	}
	return append(buf, "\x1b\\"...)
}

// TestEncodeMatchesThePlainEncoder holds the fast encoder to the plain
// one byte for byte, over the cases the speed-up could get wrong: a
// picture whose bounds do not start at the origin (read from Pix), a crop
// whose Stride is wider than its row, runs of transparent and half-transparent pixels next to opaque runs of the
// same RGB (the run cache), a cut-out, more colours than registers (the
// median cut), a size that still has to be scaled, and register rows
// with blank margins of every length (the bounded rows).
func TestEncodeMatchesThePlainEncoder(t *testing.T) {
	const cols, rows, cw, ch = 6, 3, 10, 20
	w, h := cols*cw, rows*ch

	offset := image.NewRGBA(image.Rect(7, 5, 7+w, 5+h))
	copy(offset.Pix, chromePanel(w, h).Pix)

	// A crop of a larger canvas, so Stride is wider than the picture's own
	// row. NewRGBA packs its rows, and no other case here would notice a
	// read that used the width instead.
	big := chromePanel(w+13, h+9)
	cropped := big.SubImage(image.Rect(4, 3, 4+w, 3+h)).(*image.RGBA)
	if cropped.Stride <= 4*w {
		t.Fatalf("the crop's Stride is %d, not wider than its %d-byte row", cropped.Stride, 4*w)
	}

	// Runs of 5 pixels cycling through opaque, under-half and over-half
	// alpha, all the same straight colour, so a run of one state is
	// followed by a run of another that differs only in alpha.
	runs := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := []uint8{0xff, 0x40, 0x7f, 0x80, 0x00, 0xc0}[(x/5+y)%6]
			runs.SetRGBA(x, y, color.RGBA{
				R: uint8(0xe8 * uint32(a) / 0xff), G: uint8(0xa3 * uint32(a) / 0xff),
				B: uint8(0x3d * uint32(a) / 0xff), A: a,
			})
		}
	}

	cutout := chromePanel(w, h)
	for y := h / 3; y < 2*h/3; y++ {
		for x := w / 3; x < 2*w/3; x++ {
			cutout.SetRGBA(x, y, color.RGBA{})
		}
	}

	// Three colours, each inking a span whose blank margins run from 0
	// to 6 columns on either side and differ between the rows of a band,
	// so a bounded register row starts and ends at every short and long
	// margin, the ones written as "?" repeated and the ones written "!n?".
	edges := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := y % 7; x < w-(y/6+y)%7; x++ {
			edges.SetRGBA(x, y, []color.RGBA{
				{0xe8, 0xa3, 0x3d, 0xff}, {0x1a, 0x1f, 0x26, 0xff}, {0x6c, 0x9c, 0xff, 0xff},
			}[(x/9+y)%3])
		}
	}

	for name, img := range map[string]image.Image{
		"edges":  edges,
		"chrome": chromePanel(w, h),
		"offset": offset,
		"crop":   cropped,
		"runs":   runs,
		"cutout": cutout,
		"many":   nColors(w, h, 400),
		"scaled": chromePanel(w/2+3, h/2+1),
	} {
		t.Run(name, func(t *testing.T) {
			var got []byte
			if err := (Sixel{}).Encode(&got, img, cols, rows, cw, ch); err != nil {
				t.Fatal(err)
			}
			if want := plainSixel(img, cols, rows, cw, ch); !bytes.Equal(got, want) {
				t.Fatalf("encoder emitted %d bytes, the plain encoder %d, and they differ", len(got), len(want))
			}
		})
	}
}

// BenchmarkSixelExactSizeChrome is the common case for a pixel-mode UI:
// one panel repaint, already at its placement's size. 1300x1040 px is a
// 50x20-cell panel at 26x52 px cells, a 4K screen at 33 pt.
func BenchmarkSixelExactSizeChrome(b *testing.B) {
	img := chromePanel(50*26, 20*52)
	b.ReportAllocs()
	var out []byte
	for b.Loop() {
		out = out[:0]
		if err := (Sixel{}).Encode(&out, img, 50, 20, 26, 52); err != nil {
			b.Fatal(err)
		}
	}
}
