//go:build wasip1

package host

import (
	"errors"
	"slices"
	"testing"
)

func TestRunWithoutARunnerIsNotGranted(t *testing.T) {
	SetRunner(nil)
	if err := Run("/", "go"); !errors.Is(err, ErrNotGranted) {
		t.Fatal(err)
	}
}

func TestRunPassesDirAndArgv(t *testing.T) {
	var gotDir string
	var gotArgv []string
	SetRunner(func(d string, a []string) (int, error) { gotDir, gotArgv = d, a; return 3, nil })
	t.Cleanup(func() { SetRunner(nil) })
	err := Run("/cmd", "go", "run", ".")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 || gotDir != "/cmd" || !slices.Equal(gotArgv, []string{"go", "run", "."}) {
		t.Fatal(err, gotDir, gotArgv)
	}
}
