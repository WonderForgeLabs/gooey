// Command gen draws the pictures that pictures.gooey shows, into the
// directory it is given.
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gen DIR")
	}
	for name, img := range map[string]image.Image{"harbor.png": harbor(720, 440), "moon.png": moon(240, 240), "wheel.png": wheel(440, 440)} {
		f, err := os.Create(filepath.Join(os.Args[1], name))
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}

func mix(a, b color.NRGBA, t float64) color.NRGBA {
	t = max(0, min(1, t))
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), l(a.A, b.A)}
}

// harbor is a low sun over water, with hills and one sail.
func harbor(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	night, rose, gold := color.NRGBA{28, 22, 70, 255}, color.NRGBA{214, 84, 106, 255}, color.NRGBA{255, 190, 92, 255}
	sx, sy, r := float64(w)*0.62, float64(h)*0.5, float64(h)*0.13
	shore := float64(h) * 0.6
	sky := func(y float64) color.NRGBA {
		t := y / shore
		if t < 0.6 {
			return mix(night, rose, t/0.6)
		}
		return mix(rose, gold, (t-0.6)/0.4)
	}
	for y := range h {
		for x := range w {
			fx, fy := float64(x), float64(y)
			c := sky(fy)
			d := math.Hypot(fx-sx, fy-sy)
			c = mix(c, color.NRGBA{255, 236, 170, 255}, math.Exp(-d/(r*1.6))*0.8)
			if d < r {
				c = color.NRGBA{255, 244, 206, 255}
			}
			for i, hill := range []struct{ base, amp, freq, at float64 }{{0.50, 0.07, 5, 0.4}, {0.56, 0.05, 9, 2.1}} {
				top := float64(h) * (hill.base - hill.amp*math.Sin(fx/float64(w)*hill.freq+hill.at)*math.Cos(fx/float64(w)*2.3))
				if fy > top {
					c = mix(color.NRGBA{84, 50, 104, 255}, color.NRGBA{40, 28, 74, 255}, float64(i))
				}
			}
			if fy > shore {
				deep := (fy - shore) / (float64(h) - shore)
				c = mix(mix(sky(shore*(1-deep*0.7)), color.NRGBA{16, 40, 86, 255}, 0.35+deep*0.5), night, deep*0.3)
				ripple := math.Sin(fy*0.55+math.Sin(fx*0.02)*3) * math.Sin(fx*0.05+fy)
				if wide := r * (0.5 + deep*1.6); math.Abs(fx-sx) < wide*(0.75+0.25*ripple) {
					c = mix(c, gold, 0.65*(1-deep*0.5)*(0.7+0.3*ripple))
				}
			}
			// The sail: a triangle over a hull.
			bx, by := float64(w)*0.27, float64(h)*0.74
			if fy < by && fy > by-float64(h)*0.27 && fx > bx && fx < bx+(fy-(by-float64(h)*0.27))*0.55 {
				c = color.NRGBA{250, 238, 226, 255}
			}
			if fy >= by && fy < by+float64(h)*0.035 && fx > bx-26+(fy-by) && fx < bx+72-(fy-by)*1.6 {
				c = color.NRGBA{58, 28, 52, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// moon is a disc on nothing: the picture is see-through around it.
func moon(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx, cy, r := float64(w)/2, float64(h)/2, float64(w)*0.44
	pits := [][3]float64{{-0.3, -0.35, 0.2}, {0.35, -0.05, 0.14}, {-0.1, 0.4, 0.24}, {0.3, 0.5, 0.1}, {-0.55, 0.15, 0.1}}
	for y := range h {
		for x := range w {
			dx, dy := (float64(x)-cx)/r, (float64(y)-cy)/r
			d := math.Hypot(dx, dy)
			if d > 1 {
				continue
			}
			c := mix(color.NRGBA{248, 244, 224, 255}, color.NRGBA{150, 146, 160, 255}, 0.5+dx*0.4+dy*0.3)
			for _, p := range pits {
				if math.Hypot(dx-p[0], dy-p[1]) < p[2] {
					c = mix(c, color.NRGBA{108, 104, 126, 255}, 0.45)
				}
			}
			c.A = uint8(255 * min(1, (1-d)*r/1.5))
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// wheel is every hue, paler toward the middle.
func wheel(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx, cy, r := float64(w)/2, float64(h)/2, float64(w)*0.48
	for y := range h {
		for x := range w {
			dx, dy := float64(x)-cx, float64(y)-cy
			d := math.Hypot(dx, dy) / r
			if d > 1 {
				continue
			}
			hue := math.Mod(math.Atan2(dy, dx)/(2*math.Pi)*6+6, 6)
			ch := func(n float64) uint8 {
				k := math.Mod(n+hue, 6)
				v := 1 - min(d*1.1, 1)*max(0, min(k, 4-k, 1))
				return uint8(255 * v)
			}
			img.SetNRGBA(x, y, color.NRGBA{ch(5), ch(3), ch(1), uint8(255 * min(1, (1-d)*r/1.5))})
		}
	}
	return img
}
