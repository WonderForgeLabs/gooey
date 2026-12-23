package graphics

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// plainTransmit is Kitty.Transmit as it was before it stopped
// formatting, kept as the reference: png.Encode, the base64 as a string,
// and each chunk built by fmt.Sprintf.
func plainTransmit(out *[]byte, id int, img image.Image, cols, rows int) error {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	buf := *out
	const chunk = 4096
	first := true
	for len(b64) > 0 {
		n := min(chunk, len(b64))
		last := n == len(b64)
		ctrl := ""
		if first {
			ctrl = fmt.Sprintf("a=T,f=100,q=2,c=%d,r=%d,", cols, rows)
			if id > 0 {
				ctrl += fmt.Sprintf("i=%d,", id)
			}
			first = false
		}
		m := 1
		if last {
			m = 0
		}
		buf = append(buf, fmt.Sprintf("\x1b_G%sm=%d;%s\x1b\\", ctrl, m, b64[:n])...)
		b64 = b64[n:]
	}
	*out = buf
	return nil
}

// TestTransmitMatchesThePlainTransmit holds Transmit to the plain
// version byte for byte, with and without an id, for a picture small
// enough for one chunk, a panel of many chunks, a translucent NRGBA (a
// different PNG colour type) and a paletted image, each transmitted
// twice so the second encode runs on pooled buffers.
func TestTransmitMatchesThePlainTransmit(t *testing.T) {
	translucent := image.NewNRGBA(image.Rect(0, 0, 90, 40))
	for i := range translucent.Pix {
		translucent.Pix[i] = uint8(i * 7)
	}
	paletted := image.NewPaletted(image.Rect(0, 0, 64, 64),
		color.Palette{color.RGBA{0, 0, 0, 255}, color.RGBA{0xe8, 0xa3, 0x3d, 255}})
	for i := range paletted.Pix {
		paletted.Pix[i] = uint8(i / 3 % 2)
	}
	for name, img := range map[string]image.Image{
		"small":       chromePanel(8, 8),
		"panel":       chromePanel(1300, 1040),
		"translucent": translucent,
		"paletted":    paletted,
	} {
		for _, id := range []int{0, 7} {
			for pass := 0; pass < 2; pass++ {
				got, want := []byte("prefix"), []byte("prefix")
				if err := (Kitty{}).Transmit(&got, id, img, 50, 20, 26, 52); err != nil {
					t.Fatal(err)
				}
				if err := plainTransmit(&want, id, img, 50, 20); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("%s, id %d, pass %d: Transmit wrote %d bytes, the plain version %d, and they differ",
						name, id, pass, len(got), len(want))
				}
			}
		}
	}
}

// BenchmarkKittyTransmitChrome is one kitty transmit of the same
// 1300x1040 panel BenchmarkSixelExactSizeChrome encodes.
func BenchmarkKittyTransmitChrome(b *testing.B) {
	img := chromePanel(50*26, 20*52)
	b.ReportAllocs()
	var out []byte
	for b.Loop() {
		out = out[:0]
		if err := (Kitty{}).Transmit(&out, 7, img, 50, 20, 26, 52); err != nil {
			b.Fatal(err)
		}
	}
}
