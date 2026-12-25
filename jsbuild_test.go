package gooey

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A program that serves its page from inside the page compiles. The js half
// of serve/browser is built only for GOOS=js, so nothing native sees it
// break, and neither would anything see package serve take on something a
// browser does not have. Both commands work offline, from the vendored tree.
func TestTheBrowserProgramCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the standard library for js")
	}
	for _, args := range [][]string{
		{"vet", "./serve/browser/..."},
		{"build", "-buildvcs=false", "-o", filepath.Join(t.TempDir(), "sample.wasm"), "./serve/browser/sample"},
	} {
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("GOOS=js GOARCH=wasm go %v: %v\n%s", args, err, out)
		}
	}
}
