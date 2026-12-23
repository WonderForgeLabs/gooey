//go:build !wasip1

package host

import (
	"os"
	"os/exec"
)

// Run runs name with args in dir, attached to this process's stdin,
// stdout and stderr, and waits for it. The caller gives the terminal up
// first (gooey.App.Suspend).
func Run(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
