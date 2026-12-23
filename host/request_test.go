package host

import (
	"path/filepath"
	"testing"
)

// The request is what hosts/rust/gooey-host/src/process.rs parse_request
// reads: every part ended by a NUL, the directory first.
func TestProcessRequestEndsEveryPartWithNUL(t *testing.T) {
	abs, req, err := processRequest("/cmd", "go", "run", ".")
	if err != nil {
		t.Fatal(err)
	}
	if abs != "/cmd" {
		t.Errorf("abs = %q, want /cmd", abs)
	}
	if got, want := string(req), "/cmd\x00go\x00run\x00.\x00"; got != want {
		t.Errorf("req = %q, want %q", got, want)
	}
}

func TestProcessRequestMakesTheDirectoryAbsolute(t *testing.T) {
	want, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	abs, req, err := processRequest("sub", "true")
	if err != nil {
		t.Fatal(err)
	}
	if abs != want || string(req) != want+"\x00true\x00" {
		t.Errorf("got %q, %q; want the directory %q", abs, req, want)
	}
}

func TestProcessRequestRefusesANULByte(t *testing.T) {
	for _, c := range []struct{ dir, name, arg string }{
		{"/d\x00x", "go", "a"},
		{"/d", "g\x00o", "a"},
		{"/d", "go", "a\x00b"},
	} {
		if _, req, err := processRequest(c.dir, c.name, c.arg); err == nil {
			t.Errorf("%q: no error, request %q", c, req)
		}
	}
}
