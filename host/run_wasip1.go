//go:build wasip1

package host

import (
	"fmt"
	"path/filepath"
)

// Run runs name with args in dir on the host, attached to the host's
// terminal, and waits for it. The caller gives the terminal up first
// (gooey.App.Suspend); the host does the rest of the handoff. Run calls
// the Runner registered with SetRunner; with none, it returns
// ErrNotGranted.
func Run(dir, name string, args ...string) error {
	r := currentRunner()
	if r == nil {
		return fmt.Errorf("running %s: %w", name, ErrNotGranted)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	code, err := r(abs, append([]string{name}, args...))
	if err != nil {
		return err
	}
	if code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}
