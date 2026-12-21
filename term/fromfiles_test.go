package term

import (
	"os"
	"path/filepath"
	"testing"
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
