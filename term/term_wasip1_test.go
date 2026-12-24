//go:build wasip1

package term

import (
	"os"
	"path/filepath"
	"testing"
)

// A WASI module has one stdin and cannot open it again, so Restore must
// stop the decoder without closing it: App.Suspend restores the Screen
// and then opens a new one over the same stdin.
func TestRestoreLeavesStdinOpenForTheNextScreen(t *testing.T) {
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	s.Events(4)
	s.Restore()
	if s.DecoderLeaked() {
		t.Error("Restore timed out joining the decoder")
	}
	// What ended the decoder is stdin's business: under go test it is often
	// /dev/null, which one host reads as its end and another cannot poll.
	t.Logf("DecoderErr() = %v", s.DecoderErr())
	if _, err := os.Stdin.Stat(); err != nil {
		t.Fatalf("stdin after Restore: %v", err)
	}
	next, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.tty.Stat(); err != nil {
		t.Errorf("the next Screen's input: %v", err)
	}
}

// Detect sends no queries on WASI: the host owns the terminal, a reply
// cannot be read under a deadline, and the rest of a reply would reach
// the decoder as keystrokes.
func TestDetectSendsNoQueries(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	s := FromFiles(os.Stdin, out)
	caps, err := s.Detect()
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(out.Name()); len(data) != 0 {
		t.Errorf("Detect wrote %q, want nothing", data)
	}
	if caps.CellW != DefaultCellW || caps.CellH != DefaultCellH {
		t.Errorf("cell = %dx%d, want the default %dx%d", caps.CellW, caps.CellH, DefaultCellW, DefaultCellH)
	}
}

// A registered size source answers a Screen's size, on every ask, and
// COLUMNS and LINES answer only when it cannot.
func TestSizeSourceComesBeforeTheDeclaredSize(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	t.Setenv("LINES", "24")
	t.Cleanup(func() { SetSizeSource(nil) })
	s := FromFiles(os.Stdin, os.Stdout)
	want := func(cols, rows int, when string) {
		t.Helper()
		if c, r, ok := s.SizeOK(); !ok || c != cols || r != rows {
			t.Errorf("%s: SizeOK() = %d, %d, %v, want %d, %d, true", when, c, r, ok, cols, rows)
		}
	}
	want(80, 24, "no source")
	c, r, ok := 100, 30, true
	SetSizeSource(func() (int, int, bool) { return c, r, ok })
	want(100, 30, "a source")
	c, r = 60, 20
	want(60, 20, "after a resize")
	ok = false
	want(80, 24, "a source with no answer")
	c, r, ok = 0, 0, true
	want(80, 24, "a source that answers 0x0")
	SetSizeSource(nil)
	want(80, 24, "the source removed")
	if SizeSource() != nil {
		t.Error("SizeSource() is not nil after SetSizeSource(nil)")
	}
}

// What the host learned from the terminal reaches the capabilities.
func TestDetectReadsTheHostsAnswer(t *testing.T) {
	t.Setenv("GOOEY_GRAPHICS", "sixel")
	t.Setenv("GOOEY_CELL", "9x18")
	caps, err := FromFiles(os.Stdin, os.Stdout).Detect()
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Sixel || caps.Kitty || caps.CellW != 9 || caps.CellH != 18 {
		t.Errorf("caps = %+v, want sixel at 9x18", caps)
	}
	t.Setenv("GOOEY_CELL", "0x18")
	if caps, _ := FromFiles(os.Stdin, os.Stdout).Detect(); caps.CellW != DefaultCellW {
		t.Errorf("a cell 0 wide gave %dx%d, want the default", caps.CellW, caps.CellH)
	}
}
