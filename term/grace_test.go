package term

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WonderForgeLabs/gooey/input"
)

// TestAKeyTypedInsideThePasteMarkerGraceIsDelivered is #447: ESC [ 2 is
// held for one escape timeout because it may be half a paste marker, and a
// key typed during that hold joined it into ESC [ 2 z, which means nothing,
// so all four keys vanished.
//
// FAKE TIME, because the window is one EscTimeout wide and a loaded runner
// misses it. Each row writes its second part at an exact point in it.
func TestAKeyTypedInsideThePasteMarkerGraceIsDelivered(t *testing.T) {
	const inGrace = EscTimeout + EscTimeout/2
	for _, tc := range []struct {
		name string
		at   time.Duration
		in   []string
		want []string
	}{
		{"a letter", inGrace, []string{"\x1b[2", "z"}, []string{"esc", "[", "2", "z"}},
		{"after two digits", inGrace, []string{"\x1b[20", "z"}, []string{"esc", "[", "2", "0", "z"}},
		{"a digit, then a letter", inGrace, []string{"\x1b[2", "1", "z"},
			[]string{"esc", "[", "2", "1", "z"}},
		{"a letter that makes an arrow key", inGrace, []string{"\x1b[2", "A"}, []string{"esc", "[", "2", "A"}},
		{"a letter that makes shift+tab", inGrace, []string{"\x1b[2", "Z"}, []string{"esc", "[", "2", "Z"}},
		{"enter", inGrace, []string{"\x1b[2", "\r"}, []string{"esc", "[", "2", "enter"}},
		{"an arrow key", inGrace, []string{"\x1b[2", "\x1b[A"}, []string{"esc", "[", "2", "up"}},
		{"a wide character", inGrace, []string{"\x1b[2", "世"}, []string{"esc", "[", "2", "世"}},

		// What the hold is for, and what it must still do.
		{"the rest of a paste", inGrace, []string{"\x1b[2", "00~hi\x1b[201~"}, []string{"paste:hi"}},
		{"a real key that input does not map", inGrace, []string{"\x1b[2", "4~", "a"}, []string{"a"}},
		{"a stray end marker", inGrace, []string{"\x1b[20", "1~", "a"}, []string{"a"}},

		// The hold ends with the bytes it was about.
		{"a report after the key", inGrace, []string{"\x1b[2", "z", "\x1b[24;80R", "a"},
			[]string{"esc", "[", "2", "z", "a"}},

		// Before the first timeout the bytes are one sequence, as for
		// every other CSI: a report split across two reads looks the same.
		{"a report split across reads", 0, []string{"\x1b[2", "4;80R", "a"}, []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				chunks, out := make(chan []byte), make(chan input.Event, 32)
				go func() {
					decodeLoop(chunks, out)
					close(out)
				}()
				for i, c := range tc.in {
					if i == 1 {
						time.Sleep(tc.at)
					}
					chunks <- []byte(c)
				}
				time.Sleep(4 * EscTimeout)
				close(chunks)
				var got []string
				for ev := range out {
					switch {
					case ev.IsPaste():
						got = append(got, "paste:"+ev.Paste.Text)
					default:
						got = append(got, ev.Key.String())
					}
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("%q written %v apart arrived as %q, want %q", tc.in, tc.at, got, tc.want)
				}
			})
		})
	}
}
