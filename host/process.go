// Package host holds the calls Gooey makes into the program that runs it.
//
// A native build calls the operating system. A WASI build (GOOS=wasip1)
// calls the runner registered with SetRunner. The player component
// (hosts/player) supplies one over the gooey:host process import, and the
// host decides whether the module may make the call at all
// (docs/ADR/001-wasm-core-and-rust-host.md).
package host

import (
	"errors"
	"fmt"
)

// ErrNotGranted means the host refused the call: the host grants running
// processes only with gooey --allow-process.
var ErrNotGranted = errors.New("host: not granted")

// ExitError is a child that ended with a non-zero code. A native child
// reports *exec.ExitError instead.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }
