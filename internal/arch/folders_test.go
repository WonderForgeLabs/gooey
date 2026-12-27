package arch

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestEachFolderLeadsToItsDocs also writes the CLAUDE.md files, with -update.
func TestEachFolderLeadsToItsDocs(t *testing.T) {
	for _, f := range Folders {
		file := filepath.Join(root, f.Dir, "CLAUDE.md")
		want := f.Guide(Parts)
		if *update {
			if err := os.WriteFile(file, []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != want {
			t.Errorf("%s/CLAUDE.md is not what internal/arch/folders.go says. Run: go test ./internal/arch -update", f.Dir)
		}
	}
	for _, p := range unguided(Parts, os.DirFS(root), t) {
		t.Error(p)
	}
}

// unguided says which folders lead to no page, or to the wrong one.
func unguided(parts []Part, fsys fs.FS, t *testing.T) []string {
	t.Helper()
	pkgs, err := Scan(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for dir := range pkgs {
		p, _ := partOf(parts, dir)
		if dir == "." || p == nil {
			continue // the root CLAUDE.md, and what TestImportsFollowTheMap reports
		}
		switch f := folderOf(dir); {
		case f == nil:
			out = append(out, dir+": no CLAUDE.md at or above it leads to its docs. Add it to Folders")
		case p.Layer != Programs && p.Page != "composition" && f.Page != p.Page:
			out = append(out, dir+" is described by the page "+p.Page+", and the CLAUDE.md of "+f.Dir+" leads to "+f.Page)
		}
	}
	slices.Sort(out)
	return out
}

func TestTheFolderCheckCatchesALostOne(t *testing.T) {
	parts := []Part{
		{Name: "a", Page: "serving", Dirs: []string{"new/..."}},
		{Name: "b", Page: "serving", Dirs: []string{"grpc/other"}},
		{Name: "c", Page: "control", Dirs: []string{"grpc/more"}},
	}
	got := unguided(parts, tree(map[string]string{"new/x/a.go": "", "grpc/other/a.go": "", "grpc/more/a.go": ""}), t)
	if len(got) != 2 || !strings.HasPrefix(got[0], "grpc/other is described by the page serving") ||
		!strings.HasPrefix(got[1], "new/x: no CLAUDE.md") {
		t.Errorf("got %q", got)
	}
}

// TestNoOtherFolderHasAGuide: a CLAUDE.md that Folders does not write is one
// that nothing checks.
func TestNoOtherFolderHasAGuide(t *testing.T) {
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n := d.Name(); d.IsDir() && p != "." && (n[0] == '.' || n == "vendor" || n == "node_modules" || n == "target") {
			return fs.SkipDir
		}
		dir := path.Dir(p)
		if d.Name() == "CLAUDE.md" && dir != "." && (folderOf(dir) == nil || folderOf(dir).Dir != dir) {
			t.Errorf("%s is not written from Folders (internal/arch/folders.go)", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
