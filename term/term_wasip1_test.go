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
