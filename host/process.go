// Package host holds the calls Gooey makes into the program that runs it.
//
// A native build calls the operating system. A WASI build (GOOS=wasip1)
// calls the imports of the Rust host, gooey-host (hosts/rust), which
// decides whether the module may make each call at all
// (docs/ADR/001-wasm-core-and-rust-host.md).
package host

import (
	"errors"
	"fmt"
)

// ErrNotGranted means the host refused the call: under gooey-host,
// running processes needs --allow-process.
var ErrNotGranted = errors.New("host: not granted")

// ExitError is a child that ended with a non-zero code. A native child
// reports *exec.ExitError instead.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }
