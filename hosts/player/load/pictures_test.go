package load_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/hosts/player/load"
)

// The pictures page loads its three pictures, and its line of text shows
// through the panes of glass laid over it.
func TestThePicturesPageShowsTextThroughGlass(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("go", "run", "../samples/pictures/gen", dir).CombinedOutput(); err != nil {
		t.Fatalf("drawing the pictures: %v\n%s", err, out)
	}
	page, err := os.ReadFile("../samples/pictures/pictures.gooey")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pictures.gooey"), page, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := load.Snapshot(os.DirFS(dir), "pictures.gooey", nil, 100, 34)
	if err != nil {
		t.Fatal(err)
	}
	const line = "a line of text under three panes of glass, and each hides more of it than the last"
	if !strings.Contains(got, line) || strings.Contains(got, "ERROR") {
		t.Errorf("the page reads\n%s\nwant the line %q and no error", got, line)
	}
	if !strings.Contains(got, "▀") {
		t.Errorf("no picture is drawn:\n%s", got)
	}
}
