package gooey

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The WASI terminal compiles. term/term_wasip1.go and its tests are built
// only for GOOS=wasip1, and what guards its poll_oneoff layouts is that a
// drifted one does not compile, so something has to compile it. vet
// type-checks the package with its tests; the build links an app that draws
// through it. Both work offline, from the vendored tree.
func TestTheWASITerminalCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the standard library for wasip1")
	}
	for _, args := range [][]string{
		{"vet", "./term"},
		{"build", "-buildvcs=false", "-o", filepath.Join(t.TempDir(), "state.wasm"), "./cmd/state"},
	} {
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("GOOS=wasip1 GOARCH=wasm go %v: %v\n%s", args, err, out)
		}
	}
}
