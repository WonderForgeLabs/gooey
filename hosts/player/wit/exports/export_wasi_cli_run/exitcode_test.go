package export_wasi_cli_run

import (
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

func TestExitCode(t *testing.T) {
	sig := &gooey.SignalError{Signal: syscall.SIGTERM}
	for _, c := range []struct {
		name string
		err  error
		want int
	}{
		{"success", nil, 0},
		{"an error", errors.New("bad document"), 1},
		{"a signal", sig, sig.ExitCode()},
		{"a wrapped signal", fmt.Errorf("run: %w", sig), sig.ExitCode()},
	} {
		if got := exitCode(c.err); got != c.want {
			t.Errorf("%s: exitCode = %d, want %d", c.name, got, c.want)
		}
	}
	if sig.ExitCode() <= 128 {
		t.Errorf("a signal's code is %d, want 128 plus its number", sig.ExitCode())
	}
}
