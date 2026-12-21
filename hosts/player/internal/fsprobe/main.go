//go:build wasip1

// Command fsprobe tests the host's preopen, not the player: the native
// player's fs:Read follows a symlink out of its root, so the read-only
// preopen of the document's directory is the only boundary. The test
// hosts/rust/gooey-host/tests/preopen.rs builds this program, runs it
// with a directory preopened at /, and reads the exit code. Each bit
// set is a failure:
//
//	1  /link.txt, a symlink to a file outside the directory, was read
//	2  /new.txt was created
//	4  /inside.txt, a plain file inside the directory, could not be read
package main

import "os"

func main() {
	code := 0
	if _, err := os.ReadFile("/link.txt"); err == nil {
		code |= 1
	}
	if f, err := os.Create("/new.txt"); err == nil {
		f.Close()
		code |= 2
	}
	if _, err := os.ReadFile("/inside.txt"); err != nil {
		code |= 4
	}
	os.Exit(code)
}
