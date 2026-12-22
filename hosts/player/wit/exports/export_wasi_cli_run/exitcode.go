package export_wasi_cli_run

import (
	"errors"

	"github.com/WonderForgeLabs/gooey"
)

// exitCode is the player's exit code for run's error: 0 for nil, 128
// plus the signal's number for a *gooey.SignalError (gooey.Exit's rule),
// and 1 for any other error.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if se, ok := errors.AsType[*gooey.SignalError](err); ok {
		return se.ExitCode()
	}
	return 1
}
