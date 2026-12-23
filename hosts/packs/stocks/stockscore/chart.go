package stockscore

import (
	"encoding/binary"
	"hash/adler32"
	"hash/crc32"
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

// canvas is an opaque picture, drawn by mixing in place. Its pixels are
// the rows of a PNG as the file holds them, three bytes each after a
// row's filter byte, and its blends are whole-number ones, because a
// pack's every instruction counts against the host's fuel for the call.
type canvas struct {
	w, h, stride int
	pix          []byte
}

func newCanvas(w, h int) *canvas {
	c := &canvas{w: w, h: h, stride: 1 + w*3, pix: make([]byte, h*(1+w*3))}
	for x := range w {
		p := c.pix[1+x*3:]
		p[0], p[1], p[2] = uint8(night.r), uint8(night.g), uint8(night.b)
	}
	c.repeat(0, 1, h)
	return c
}

// repeat copies row y over the rows from one to another.
func (c *canvas) repeat(y, from, to int) {
	row := c.pix[y*c.stride : (y+1)*c.stride]
	for ; from < to; from++ {
		copy(c.pix[from*c.stride:], row)
	}
}

// blend mixes t of a colour, from 0 to 1, into one pixel.
func (c *canvas) blend(x, y int, with rgb, t float64) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || t <= 0 {
		return
	}
	c.mix(1+y*c.stride+x*3, int32(with.r), int32(with.g), int32(with.b), int32(min(1, t)*256))
}

// mix is blend on a known pixel, with the share in 256ths.
func (c *canvas) mix(at int, r, g, b, t int32) {
	p := c.pix[at : at+3 : at+3]
	p[0] = uint8(int32(p[0]) + (r-int32(p[0]))*t>>8)
	p[1] = uint8(int32(p[1]) + (g-int32(p[1]))*t>>8)
	p[2] = uint8(int32(p[2]) + (b-int32(p[2]))*t>>8)
}

// png is the picture as a PNG file, stored rather than compressed: the
// file goes no further than the player, and compressing it would be most
// of the call's fuel. image/png would copy every pixel twice first.
func (c *canvas) png() []byte {
	const block = 0xffff // the most a stored block holds
	n := len(c.pix)
	blocks := (n + block - 1) / block
	be := binary.BigEndian
	out := make([]byte, 0, n+blocks*5+63)
	out = append(out, "\x89PNG\r\n\x1a\n"...)
	chunk := func(kind string, size int, data func()) {
		out = be.AppendUint32(out, uint32(size))
		from := len(out)
		out = append(out, kind...)
		data()
		out = be.AppendUint32(out, crc32.ChecksumIEEE(out[from:]))
	}
	chunk("IHDR", 13, func() {
		out = be.AppendUint32(out, uint32(c.w))
		out = be.AppendUint32(out, uint32(c.h))
		out = append(out, 8, 2, 0, 0, 0) // eight bits each of red, green and blue
	})
	chunk("IDAT", 2+blocks*5+n+4, func() {
		out = append(out, 0x78, 0x01)
		for at := 0; at < n; at += block {
			size := min(block, n-at)
			last := byte(0)
			if at+size == n {
				last = 1
			}
			out = append(out, last, byte(size), byte(size>>8), ^byte(size), ^byte(size>>8))
			out = append(out, c.pix[at:at+size]...)
		}
		out = be.AppendUint32(out, adler32.Checksum(c.pix))
	})
	chunk("IEND", 0, func() {})
	return out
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
		// mix, written out: this loop is most of the picture's cost.
		pix := p.c.pix
		for at := 1 + from*p.c.stride + x*3; at+2 < len(pix) && share > 0xff; at += p.c.stride {
			t := share >> 8
			r0, g0, b0 := int32(pix[at]), int32(pix[at+1]), int32(pix[at+2])
			pix[at] = uint8(r0 + (r-r0)*t>>8)
			pix[at+1] = uint8(g0 + (g-g0)*t>>8)
			pix[at+2] = uint8(b0 + (b-b0)*t>>8)
			share -= step
		}
		for row := int(y - half - 1); row <= int(y+half+1); row++ {
			p.c.blend(x, row, colour, half+0.5-math.Abs(float64(row)-y))
		}
	}
}

// band tints the rows of a chart with nothing on it but its grid. Every
// row of those is one of two, with a grid line along it or without, so
// each is mixed once and copied.
func (c *canvas) band(from, to int, with rgb) {
	plain, lined := -1, -1
	for y := from; y < to; y++ {
		first := &plain
		if y%(c.h/5) == 0 && y > 0 {
			first = &lined
		}
		if *first >= 0 {
			c.repeat(*first, y, y+1)
			continue
		}
		*first = y
		for x := range c.w {
			c.blend(x, y, with, 0.10)
		}
	}
}

// chart is the picked stock's week: the line from cold at its low to hot
// at its high, a band for each end of the range, a gold dashed line at
// what the held shares cost each, and a dot at the price now.
func chart(body, pick, gameText string) ([]byte, error) {
	c := newCanvas(chartW, chartH)
	for d := 1; d < 7; d++ {
		c.blend(d*c.w/7, 0, grid, 0.8)
	}
	c.repeat(0, 1, c.h)
	for i := 1; i < 5; i++ {
		for x := range c.w {
			c.blend(x, i*c.h/5, grid, 0.8)
		}
	}
	q, ok := quoted(body, pick)
	if !ok || len(q.week) < 2 {
		return c.png(), nil
	}
	low, high := q.span()
	p := plot{c: c, week: append(q.week[:len(q.week):len(q.week)], float64(q.cents)/100), right: c.w - 14, low: low, high: high, top: 22, base: float64(c.h) - 22}
	quarter := (p.base - p.top) / 4
	c.band(0, int(p.top+quarter), hot)
	c.band(int(p.base-quarter), c.h, cold)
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
	return c.png(), nil
}

// spark is one stock's week as a strip a single cell high.
func spark(body, pick string) ([]byte, error) {
	c := newCanvas(sparkW, sparkH)
	if q, ok := quoted(body, pick); ok && len(q.week) >= 2 {
		low, high := q.span()
		plot{c: c, week: q.week, right: c.w - 1, low: low, high: high, top: 3, base: float64(c.h) - 4}.line(2.2, 0.5)
	}
	return c.png(), nil
}
