//go:build wasip1

package term

import (
	"os"
	"strconv"

	"golang.org/x/term"
)

// WASI gives a module stdin, stdout and stderr but no terminal control:
// no raw mode, no window size, no resize notice. The host that launches
// the module owns those. It puts its terminal in raw mode before the
// module starts and restores it after, and declares the size in COLUMNS
// and LINES. The module then reads key bytes from stdin and writes
// escape sequences to stdout, which WASI already allows.

func openTerminal() (*Screen, error) { return FromFiles(os.Stdin, os.Stdout), nil }

// makeRaw does nothing: the host put the terminal in raw mode.
func (s *Screen) makeRaw() (*term.State, error) { return nil, nil }

func (s *Screen) restoreRaw(*term.State) {}

// hostSize reads the size the host declared in COLUMNS and LINES.
func hostSize() (cols, rows int, ok bool) {
	c, _ := strconv.Atoi(os.Getenv("COLUMNS"))
	r, _ := strconv.Atoi(os.Getenv("LINES"))
	if c <= 0 || r <= 0 {
		return 0, 0, false
	}
	return c, r, true
}
