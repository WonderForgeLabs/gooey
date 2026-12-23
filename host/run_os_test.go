//go:build !wasip1

package host

import (
	"errors"
	"os/exec"
	"testing"
)

func TestRunWaitsAndReportsTheExit(t *testing.T) {
	if err := Run(t.TempDir(), "true"); err != nil {
		t.Fatalf("true: %v", err)
	}
	var ee *exec.ExitError
	if err := Run(t.TempDir(), "false"); !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("false: got %v, want exit status 1", err)
	}
}
