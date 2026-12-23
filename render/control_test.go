package render

import (
	"strings"
	"testing"
)

// Text from a file or the web is drawn, never sent to the terminal as a
// command.
func TestNoControlCharacterReachesTheTerminal(t *testing.T) {
	b := NewBuffer(40, 3)
	b.SetString(0, 0, "a\x1b]0;owned\x07b\r\nc\td\x9b31me\x7f", Style{})
	b.Set(0, 1, '\x1b', Style{})
	b.SetCell(1, 1, Cell{Rune: '\r', Cluster: "\r\n"})
	b.Restore(2, 1, Cell{Rune: '\b'})
	for i, c := range b.Cells {
		if strings.ContainsFunc(c.Text(), isControl) {
			t.Errorf("cell %d holds %q", i, c.Text())
		}
	}
	if got := b.At(0, 0).Rune; got != 'a' {
		t.Errorf("the text itself is gone: %q", got)
	}
}
