package render

import (
	"io"
	"strconv"
)

// Synchronized output (DEC mode 2026): everything between BeginSync and
// EndSync is presented by the terminal as ONE atomic update instead of
// being drawn as it arrives.
//
// A frame here is a full-buffer repaint of thousands of cells, so a
// terminal that refreshes mid-write shows a half-old, half-new screen —
// the tearing seen during hot reload, where the top of the tree was the
// new tree and the bottom was still the old one. Bracketing the write
// makes that unobservable.
//
// It is emitted UNCONDITIONALLY and needs no capability check: an
// unrecognized DECSET/DECRST is defined to be ignored, so on a terminal
// without mode 2026 these are eight bytes that do nothing.
const (
	BeginSync = "\x1b[?2026h"
	EndSync   = "\x1b[?2026l"
)

// Flush writes the WHOLE buffer to w as ANSI escape sequences, encoding
// color at the given depth — the buffer itself is always 24-bit, so
// downsampling happens here and nowhere else. The write is bracketed in
// synchronized output, so the frame lands atomically.
//
// This is the one-shot path: every cell, every time, no memory of what
// the terminal was showing. It is what a screenshot wants and what
// gooey.Compose does. An interactive host wants Flusher instead, which
// remembers the previous buffer and sends only the difference.
func Flush(w io.Writer, b *Buffer, depth ColorDepth) error {
	return FlushCells(w, b, depth, true)
}

// FlushCells is Flush with the synchronization bracket under the
// caller's control. A host that emits more than the cell plane in one
// frame — graphics placements after the cells, in Frame.Flush — brackets
// the whole sequence itself rather than nesting a second one here.
func FlushCells(w io.Writer, b *Buffer, depth ColorDepth, sync bool) error {
	var out []byte
	if sync {
		out = append(out, BeginSync...)
	}
	out = append(out, "\x1b[H"...) // home
	var e emitter
	for y := 0; y < b.H; y++ {
		if y > 0 {
			out = append(out, "\r\n"...)
		}
		out = e.run(out, b, 0, b.W, y, depth)
	}
	out = append(out, "\x1b[0m"...)
	if sync {
		out = append(out, EndSync...)
	}
	_, err := w.Write(out)
	return err
}

// appendSGR appends the SGR sequence that sets exactly style s: a reset,
// then each attribute and colour it holds.
//
// It appends rather than returning a string because it runs once per
// style change on every flush, and a half-block picture changes style on
// nearly every cell. Built from fmt.Sprintf and strings.Join it cost six
// allocations a change, and a full 147x41 half-block frame spent 3.5 ms
// here against 0.27 ms appended (arm64). The bytes are the same:
// TestAppendSGRMatchesThePlainSGR keeps the old version as its reference.
func appendSGR(dst []byte, s Style, depth ColorDepth) []byte {
	dst = append(dst, "\x1b[0"...)
	if s.Bold {
		dst = append(dst, ";1"...)
	}
	if s.Dim {
		dst = append(dst, ";2"...)
	}
	if s.Underline {
		dst = append(dst, ";4"...)
	}
	if s.Reverse {
		dst = append(dst, ";7"...)
	}
	if s.Fg.Set {
		dst = appendColorSGR(append(dst, ';'), s.Fg, depth, true)
	}
	if s.Bg.Set {
		dst = appendColorSGR(append(dst, ';'), s.Bg, depth, false)
	}
	return append(dst, 'm')
}

// appendColorSGR appends one color as SGR parameters for the given depth.
// The three forms are genuinely different escape grammars, not a
// truncation of one another: 38;2;r;g;b, 38;5;idx, and the bare
// 30-37/90-97 (40-47/100-107 for background) attribute numbers.
func appendColorSGR(dst []byte, c Color, depth ColorDepth, fg bool) []byte {
	lead := int64(48)
	if fg {
		lead = 38
	}
	switch depth {
	case Color256:
		dst = strconv.AppendInt(dst, lead, 10)
		dst = append(dst, ";5;"...)
		return strconv.AppendInt(dst, int64(Quantize256(c)), 10)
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
		return strconv.AppendInt(dst, int64(base+i), 10)
	default:
		dst = strconv.AppendInt(dst, lead, 10)
		dst = append(dst, ";2;"...)
		dst = strconv.AppendUint(dst, uint64(c.R), 10)
		dst = append(dst, ';')
		dst = strconv.AppendUint(dst, uint64(c.G), 10)
		dst = append(dst, ';')
		return strconv.AppendUint(dst, uint64(c.B), 10)
	}
}
