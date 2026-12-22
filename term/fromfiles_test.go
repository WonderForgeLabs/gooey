package term

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A Screen built from two files writes to the output file only: a WASI
// module reads stdin and writes stdout, and nothing may land on stdin.
func TestFromFilesWritesToTheOutputFile(t *testing.T) {
	dir := t.TempDir()
	in, err := os.Create(filepath.Join(dir, "in"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	s := FromFiles(in, out)
	if s.File() != out {
		t.Fatalf("File() = %v, want the output file", s.File().Name())
	}
	s.EnablePaste()
	if err := s.SetClipboard("x"); err != nil {
		t.Fatal(err)
	}
	inData, _ := os.ReadFile(in.Name())
	outData, _ := os.ReadFile(out.Name())
	if len(inData) != 0 {
		t.Errorf("input file got %q, want nothing", inData)
	}
	if len(outData) == 0 {
		t.Error("output file got nothing")
	}
}

// A Screen built from two files decodes keys from the input file, not
// from the output file it writes to, and Restore still joins that
// decoder.
func TestFromFilesDecodesTheInputFile(t *testing.T) {
	if runtime.GOOS == "wasip1" {
		t.Skip("WASI has no pipes")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	s := FromFiles(r, out)
	evs := s.Events(4)
	w.Write([]byte("k"))
	select {
	case ev := <-evs:
		if !ev.IsKey() || ev.Key.Rune != 'k' {
			t.Fatalf("decoder delivered %+v, want rune k", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("decoder never delivered the key written to the input file")
	}
	s.Restore()
	if s.DecoderLeaked() {
		t.Error("Restore timed out joining the decoder")
	}
}
