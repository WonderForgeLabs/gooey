package arch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEachDesignRecordHasAStatus(t *testing.T) {
	var files []string
	for _, dir := range []string{"specs", "plans", "ADR"} {
		found, err := filepath.Glob(filepath.Join(root, "docs", dir, "*.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if name := filepath.Base(f); name != "README.md" {
				files = append(files, dir+"/"+name)
			}
		}
	}
	if len(files) < 50 {
		t.Fatalf("found %d records, so the search is broken", len(files))
	}
	for _, p := range recordProblems(Records, files) {
		t.Error(p)
	}
}

func TestTheRecordCheckCatchesWhatIsMissing(t *testing.T) {
	files := []string{"specs/2026-01-01-a.md", "specs/2026-01-02-b.md"}
	good := func() []Record {
		return []Record{
			{File: "specs/2026-01-01-a.md", Status: Built, Page: "markup", Says: "s", Later: []string{"specs/2026-01-02-b.md"}},
			{File: "specs/2026-01-02-b.md", Status: Partly, Page: "markup", Says: "s", Left: "l"},
		}
	}
	if got := recordProblems(good(), files); len(got) != 0 {
		t.Errorf("two good records have problems: %q", got)
	}
	for want, edit := range map[string]func([]Record) []Record{
		"specs/2026-01-02-b.md has no line":              func(r []Record) []Record { r[0].Later = nil; return r[:1] },
		"specs/2026-01-03-c.md, and there is no such":    func(r []Record) []Record { r[0].File = "specs/2026-01-03-c.md"; return r },
		"specs/2026-01-01-a.md twice":                    func(r []Record) []Record { return append(r, r[0]) },
		"does not start with its date":                   func(r []Record) []Record { r[0].File = "specs/a.md"; return r },
		"no Status that this package has":                func(r []Record) []Record { r[0].Status = "Done"; return r },
		"no page called old":                             func(r []Record) []Record { r[0].Page = "old"; return r },
		"specs/2026-01-01-a.md needs a Says":             func(r []Record) []Record { r[0].Says = ""; return r },
		"specs/2026-01-02-b.md is not all built":         func(r []Record) []Record { r[1].Left = ""; return r },
		"specs/2026-01-01-a.md is built, and has a Left": func(r []Record) []Record { r[0].Left = "l"; return r },
		"changed by specs/2026-01-03-c.md":               func(r []Record) []Record { r[0].Later[0] = "specs/2026-01-03-c.md"; return r },
	} {
		got := recordProblems(edit(good()), files)
		if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, want) }) {
			t.Errorf("got %q, want one that says %q", got, want)
		}
	}
}

func TestRecordTablesLinkFromWhereTheyAre(t *testing.T) {
	for page, want := range map[string]string{
		"docs/specs/README.md":           "](2026-08-25-clipping.md) | Built",
		"docs/architecture/rendering.md": "](../specs/2026-08-25-clipping.md) | Built",
	} {
		got := recordTables(page)
		if !strings.Contains(got, want) {
			t.Errorf("the table for %s does not say %q:\n%s", page, want, got)
		}
		if all := strings.Contains(got, "-popup.md"); all != (page == "docs/specs/README.md") {
			t.Errorf("the table for %s has the wrong records", page)
		}
	}
	for _, r := range Records {
		if _, err := os.Stat(filepath.Join(root, "docs", r.File)); err != nil {
			t.Error(err)
		}
	}
}
