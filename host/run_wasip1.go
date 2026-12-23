//go:build wasip1

package host

import (
	"fmt"
	"unsafe"
)

// The answers of gooey_host.process_run (hosts/rust/gooey-host/src/process.rs).
const (
	processOK         = 0
	processRefused    = 1
	processNotStarted = 2
	processBadRequest = 3
)

// processRun runs the request on the host and writes the child's exit
// code to *exit. The request is processRequest's encoding. The directory
// is a path in the module's file system; the host maps it to its own.
//
//go:wasmimport gooey_host process_run
//go:noescape
func processRun(req unsafe.Pointer, reqLen uint32, exit *int32) uint32

// Run runs name with args in dir on the host, attached to the host's
// terminal, and waits for it. The caller gives the terminal up first
// (gooey.App.Suspend); the host does the rest of the handoff.
func Run(dir, name string, args ...string) error {
	abs, req, err := processRequest(dir, name, args...)
	if err != nil {
		return err
	}
	var code int32
	switch r := processRun(unsafe.Pointer(unsafe.SliceData(req)), uint32(len(req)), &code); r {
	case processOK:
		if code != 0 {
			return &ExitError{Code: int(code)}
		}
		return nil
	case processRefused:
		return fmt.Errorf("running %s: %w", name, ErrNotGranted)
	case processNotStarted:
		return fmt.Errorf("host: %s did not start", name)
	case processBadRequest:
		return fmt.Errorf("host: the host refused the request to run %s in %s", name, abs)
	default:
		return fmt.Errorf("host: process_run answered %d", r)
	}
}
