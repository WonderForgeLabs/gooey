package stockscore

import (
	"bytes"
	"image"
	"image/png"
	"math"
)

// The pictures' sizes in pixels: ten by twenty to a cell, for the page's
// 71 by 13 chart and 11 by 1 strips.
const (
	chartW, chartH = 710, 260
	sparkW, sparkH = 110, 20
)

type rgb struct{ r, g, b float64 }

var (
	night  = rgb{13, 17, 34}
	grid   = rgb{38, 46, 74}
	cold   = rgb{45, 212, 191} // the week's low
	middle = rgb{129, 140, 248}
	hot    = rgb{251, 113, 133} // the week's high
	gold   = rgb{250, 204, 21}
	white  = rgb{255, 255, 255}
)

func (a rgb) mix(b rgb, t float64) rgb {
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

// heat is the colour of a height: cold at the low, hot at the high.
func heat(t float64) rgb {
	if t < 0.5 {
		return cold.mix(middle, max(0, t)*2)
	}
	return middle.mix(hot, min(1, t)*2-1)
}

// canvas is an opaque picture, drawn by mixing in place. Its blends are
// whole-number ones, because a pack's every instruction counts against
// the host's fuel for the call.
type canvas struct {
	w, h int
	img  *image.NRGBA
}

func newCanvas(w, h int) *canvas {
	c := &canvas{w, h, image.NewNRGBA(image.Rect(0, 0, w, h))}
	row := c.img.Pix[:w*4]
	for i := 0; i < len(row); i += 4 {
		row[i], row[i+1], row[i+2], row[i+3] = uint8(night.r), uint8(night.g), uint8(night.b), 0xff
	}
	for y := 1; y < h; y++ {
		copy(c.img.Pix[y*c.img.Stride:], row)
	}
	return c
}

// blend mixes t of a colour, from 0 to 1, into one pixel.
func (c *canvas) blend(x, y int, with rgb, t float64) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || t <= 0 {
		return
	}
	c.mix(y*c.img.Stride+x*4, int32(with.r), int32(with.g), int32(with.b), int32(min(1, t)*256))
}

// mix is blend on a known pixel, with the share in 256ths.
func (c *canvas) mix(at int, r, g, b, t int32) {
	p := c.img.Pix[at : at+3 : at+3]
	p[0] = uint8(int32(p[0]) + (r-int32(p[0]))*t>>8)
	p[1] = uint8(int32(p[1]) + (g-int32(p[1]))*t>>8)
	p[2] = uint8(int32(p[2]) + (b-int32(p[2]))*t>>8)
}

// png is the picture as a PNG file, stored rather than compressed: the
// file goes no further than the player, and compressing it would be
// most of the call's fuel.
func (c *canvas) png() ([]byte, error) {
	var b bytes.Buffer
	b.Grow(c.w*c.h*3 + 4096)
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	err := enc.Encode(&b, c.img)
	return b.Bytes(), err
}

// plot maps a week of prices onto a canvas, with margins above and below.
type plot struct {
	c         *canvas
	week      []float64
	right     int // the column the week ends at
	low, high float64
	top, base float64
}

// y is the row of a price; t is its height from the low (0) to the high.
func (p plot) y(price float64) float64 { return p.base - p.t(price)*(p.base-p.top) }
func (p plot) t(price float64) float64 {
	if p.high-p.low < 1e-9 {
		return 0.5
	}
	return (price - p.low) / (p.high - p.low)
}

// at is the price at column x, between the two nearest samples.
func (p plot) at(x float64) float64 {
	f := x / float64(p.right) * float64(len(p.week)-1)
	i := min(max(int(f), 0), len(p.week)-2)
	return p.week[i] + (p.week[i+1]-p.week[i])*(f-float64(i))
}

// line draws the week, width pixels thick, over a fill that fades down.
func (p plot) line(width, fill float64) {
	for x := range p.right + 1 {
		price := p.at(float64(x))
		y, t := p.y(price), p.t(price)
		slope := (p.y(p.at(float64(x)+0.5)) - p.y(p.at(float64(x)-0.5)))
		half := width / 2 * math.Sqrt(1+slope*slope)
		colour := heat(t)
		r, g, b := int32(colour.r), int32(colour.g), int32(colour.b)
		// The fill's share falls evenly to nothing at the bottom, in 65536ths.
		from := max(0, int(y))
		share := int32(fill * 65536)
		step := share / int32(max(1, p.c.h-from))
		for row := from; row < p.c.h; row++ {
			p.c.mix(row*p.c.img.Stride+x*4, r, g, b, share>>8)
			share -= step
		}
		for row := int(y - half - 1); row <= int(y+half+1); row++ {
			p.c.blend(x, row, colour, half+0.5-math.Abs(float64(row)-y))
		}
	}
}

// chart is the picked stock's week: the line from cold at its low to hot
// at its high, a band for each end of the range, a gold dashed line at
// what the held shares cost each, and a dot at the price now.
func chart(body, pick, gameText string) ([]byte, error) {
	c := newCanvas(chartW, chartH)
	for x := 0; x < c.w; x++ {
		for i := 1; i < 5; i++ {
			c.blend(x, i*c.h/5, grid, 0.8)
		}
	}
	for d := 1; d < 7; d++ {
		for y := range c.h {
			c.blend(d*c.w/7, y, grid, 0.8)
		}
	}
	q, ok := quoted(body, pick)
	if !ok || len(q.week) < 2 {
		return c.png()
	}
	low, high := q.span()
	p := plot{c: c, week: append(q.week[:len(q.week):len(q.week)], float64(q.cents)/100), right: c.w - 14, low: low, high: high, top: 22, base: float64(c.h) - 22}
	quarter := (p.base - p.top) / 4
	for x := range c.w {
		for y := 0; y < int(p.top+quarter); y++ {
			c.blend(x, y, hot, 0.10)
		}
		for y := int(p.base - quarter); y < c.h; y++ {
			c.blend(x, y, cold, 0.10)
		}
	}
	p.line(3.4, 0.42)
	if g, err := readGame(gameText); err == nil {
		s, _ := picked(pick)
		b, _ := read(body)
		if h := g.Held[s.ID]; h.Shares > 0 && b.demo == g.Demo {
			// A cost outside the week's range sits at the picture's edge.
			y := min(max(p.y(float64(h.Cost)/float64(h.Shares)/100), 3), float64(c.h-4))
			for x := range c.w {
				if x%18 < 11 {
					c.blend(x, int(y), gold, 0.95)
					c.blend(x, int(y)+1, gold, 0.95)
				}
			}
		}
	}
	x, y := float64(p.right), p.y(float64(q.cents)/100)
	for dy := -12; dy <= 12; dy++ {
		for dx := -12; dx <= 12; dx++ {
			d := math.Hypot(float64(dx), float64(dy))
			px, py := int(x)+dx, int(y)+dy
			c.blend(px, py, heat(p.t(float64(q.cents)/100)), 0.5*(1-d/12))
			c.blend(px, py, white, 5.5-d)
		}
	}
	return c.png()
}

// spark is one stock's week as a strip a single cell high.
func spark(body, pick string) ([]byte, error) {
	c := newCanvas(sparkW, sparkH)
	if q, ok := quoted(body, pick); ok && len(q.week) >= 2 {
		low, high := q.span()
		plot{c: c, week: q.week, right: c.w - 1, low: low, high: high, top: 3, base: float64(c.h) - 4}.line(2.2, 0.5)
	}
	return c.png()
}
