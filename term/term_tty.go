//go:build !wasip1

package term

import (
	"os"

	"golang.org/x/term"
)

// openTerminal opens the controlling terminal, which carries both input
// and output.
func openTerminal() (*Screen, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return FromFile(tty), nil
}

// makeRaw puts the terminal in raw mode and returns the state to restore.
func (s *Screen) makeRaw() (*term.State, error) {
	var st *term.State
	err := s.control(func(fd int) error {
		var e error
		st, e = term.MakeRaw(fd)
		return e
	})
	return st, err
}

func (s *Screen) restoreRaw(st *term.State) {
	s.control(func(fd int) error { return term.Restore(fd, st) })
}

// hostSize is the size a host declares when the terminal cannot answer.
// A native process has no such declaration.
func hostSize() (cols, rows int, ok bool) { return 0, 0, false }

// probeTerminal is true: Detect sends its queries and reads the replies
// under a read deadline.
const probeTerminal = true

// hostGraphics does nothing: a native process asks the terminal itself.
func hostGraphics(*Caps) {}

// inputState is empty on a tty: Close cancels a pending Read.
type inputState struct{}

func (s *Screen) readInput(p []byte) (int, error) { return s.tty.Read(p) }

// stopInput closes the tty, which cancels the decoder's pending Read.
func (s *Screen) stopInput() { s.tty.Close() }
