package render

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// plainSGR is the SGR builder as it was before it appended, kept as the
// reference appendSGR must match byte for byte: a []string of parameters,
// fmt.Sprintf for each colour and strings.Join to finish.
func plainSGR(s Style, depth ColorDepth) string {
	parts := []string{"0"}
	if s.Bold {
		parts = append(parts, "1")
	}
	if s.Dim {
		parts = append(parts, "2")
	}
	if s.Underline {
		parts = append(parts, "4")
	}
	if s.Reverse {
		parts = append(parts, "7")
	}
	if s.Fg.Set {
		parts = append(parts, plainColorSGR(s.Fg, depth, true))
	}
	if s.Bg.Set {
		parts = append(parts, plainColorSGR(s.Bg, depth, false))
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// plainColorSGR is colorSGR as it was, the reference for appendColorSGR.
func plainColorSGR(c Color, depth ColorDepth, fg bool) string {
	lead := 48
	if fg {
		lead = 38
	}
	switch depth {
	case Color256:
		return fmt.Sprintf("%d;5;%d", lead, Quantize256(c))
	case Color16:
		i := Quantize16(c)
		base := 40
		if fg {
			base = 30
		}
		if i >= 8 { // bright half: the aixterm 90-97 / 100-107 range
			base += 60
			i -= 8
		}
		return strconv.Itoa(base + i)
	default:
		return fmt.Sprintf("%d;2;%d;%d;%d", lead, c.R, c.G, c.B)
	}
}

// TestAppendSGRMatchesThePlainSGR compares the two for every attribute
// combination at every depth, each with foreground and background unset,
// at the channel extremes, on some xterm cube and grey-ramp levels, and
// at random. A flush is a sequence of these, so equal sequences are
// equal frames.
func TestAppendSGRMatchesThePlainSGR(t *testing.T) {
	colors := []Color{{}, RGB(0, 0, 0), RGB(255, 255, 255), RGB(9, 99, 100),
		RGB(95, 135, 175), RGB(128, 128, 128), RGB(238, 238, 238), RGB(205, 0, 0)}
	rng := rand.New(rand.NewSource(1))
	for len(colors) < 48 {
		colors = append(colors, RGB(uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256))))
	}
	for _, depth := range []ColorDepth{TrueColor, Color256, Color16} {
		for attrs := 0; attrs < 16; attrs++ {
			for _, fg := range colors {
				for _, bg := range colors {
					s := Style{Fg: fg, Bg: bg,
						Bold: attrs&1 != 0, Dim: attrs&2 != 0, Underline: attrs&4 != 0, Reverse: attrs&8 != 0}
					want := plainSGR(s, depth)
					got := string(appendSGR([]byte("prefix"), s, depth))
					if got != "prefix"+want {
						t.Fatalf("depth %d, %+v: appendSGR wrote %q, want %q", depth, s, got, "prefix"+want)
					}
				}
			}
		}
	}
}

// BenchmarkFlushHalfblockFrame is the worst case for SGR: a 147x41
// half-block picture, where nearly every cell changes style.
func BenchmarkFlushHalfblockFrame(b *testing.B) {
	buf := NewBuffer(147, 41)
	for y := 0; y < 41; y++ {
		for x := 0; x < 147; x++ {
			buf.Set(x, y, '▀', Style{Fg: RGB(uint8(x*3), uint8(y*5), uint8(x+y)), Bg: RGB(uint8(x*7), uint8(y), 40)})
		}
	}
	f := NewFlusher()
	var dst []byte
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		f.Invalidate()
		dst = f.Encode(dst[:0], buf, TrueColor)
	}
}
