package graphics

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"sync"
)

// Kitty encodes via the Kitty graphics protocol: PNG transmitted as
// base64 in chunked APC sequences, displayed at the cursor and scaled
// to a cell rectangle (c=cols,r=rows).
//
// It is the one protocol with placement identity (IDEncoder). An image
// transmitted with i=ID stays in the terminal's store, so a later frame
// can re-place it (a=p), replace its pixels (a=T with the same id), or
// delete it (a=d) — all without re-sending the PNG. That is what lets an
// incremental frame move a picture for thirty bytes.
//
// The delete forms are a case distinction, not a spelling: d=i deletes
// the PLACEMENTS of an image and keeps the pixels, d=I deletes the image
// data too. Moving an image wants the first; a component that vanished
// wants the second, or the terminal accumulates every picture the session
// ever showed.
type Kitty struct{}

func (Kitty) Name() string { return "kitty" }

func (k Kitty) Encode(out *[]byte, img image.Image, cols, rows, cellW, cellH int) error {
	return k.Transmit(out, 0, img, cols, rows, cellW, cellH)
}

// Transmit sends img under id (omitted when id is zero, which is the
// anonymous one-shot form) and displays it at the cursor.
//
// It runs on every frame that changes a kitty image, so it allocates
// little: the PNG encoder's buffers come from a pool, the base64 is
// written into one buffer rather than a string, and each chunk is
// appended to out rather than formatted by fmt.Sprintf. The bytes are the
// same as before (TestTransmitMatchesThePlainTransmit); the PNG encode
// itself is most of the cost and is unchanged.
func (Kitty) Transmit(out *[]byte, id int, img image.Image, cols, rows, _, _ int) error {
	var pngBuf bytes.Buffer
	if err := kittyPNG.Encode(&pngBuf, img); err != nil {
		return err
	}
	raw := pngBuf.Bytes()
	b64 := make([]byte, base64.StdEncoding.EncodedLen(len(raw)))
	base64.StdEncoding.Encode(b64, raw)

	buf := *out
	const chunk = 4096
	first := true
	for len(b64) > 0 {
		n := min(chunk, len(b64))
		buf = append(buf, "\x1b_G"...)
		if first {
			// a=T: transmit and display; f=100: PNG; q=2: suppress responses
			buf = append(buf, "a=T,f=100,q=2,c="...)
			buf = strconv.AppendInt(buf, int64(cols), 10)
			buf = append(buf, ",r="...)
			buf = strconv.AppendInt(buf, int64(rows), 10)
			buf = append(buf, ',')
			if id > 0 {
				buf = append(buf, "i="...)
				buf = strconv.AppendInt(buf, int64(id), 10)
				buf = append(buf, ',')
			}
			first = false
		}
		if n == len(b64) {
			buf = append(buf, "m=0;"...)
		} else {
			buf = append(buf, "m=1;"...)
		}
		buf = append(buf, b64[:n]...)
		buf = append(buf, "\x1b\\"...)
		b64 = b64[n:]
	}
	*out = buf
	return nil
}

// kittyPNG is png.Encode's default encoder with its buffers pooled: the
// zlib writer it otherwise allocates per image is most of a transmit's
// garbage. The compression level is the default, as before, so the PNG
// bytes do not change.
//
// The cost: the encoder keeps its last image and writer in unexported
// fields, so the pool holds the most recent picture and its PNG bytes
// until sync.Pool drops them, two garbage collections later.
var kittyPNG = png.Encoder{BufferPool: &pngPool{}}

// pngPool is a png.EncoderBufferPool over a sync.Pool, so concurrent
// transmits are safe.
type pngPool struct{ p sync.Pool }

func (b *pngPool) Get() *png.EncoderBuffer {
	e, _ := b.p.Get().(*png.EncoderBuffer)
	return e
}

func (b *pngPool) Put(e *png.EncoderBuffer) { b.p.Put(e) }

func (Kitty) Place(out *[]byte, id, cols, rows int) {
	*out = append(*out, fmt.Sprintf("\x1b_Ga=p,i=%d,c=%d,r=%d,q=2\x1b\\", id, cols, rows)...)
}

func (Kitty) Delete(out *[]byte, id int, data bool) {
	d := "i"
	if data {
		d = "I"
	}
	*out = append(*out, fmt.Sprintf("\x1b_Ga=d,d=%s,i=%d,q=2\x1b\\", d, id)...)
}
