package arch

import (
	"flag"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

var update = flag.Bool("update", false, "write the arch blocks in docs again")

const root = "../.."

func TestImportsFollowTheMap(t *testing.T) {
	pkgs, err := Scan(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	// A scan that reads nothing finds nothing wrong.
	if len(pkgs) < 50 {
		t.Fatalf("the scan found %d packages in the whole tree, so it is broken", len(pkgs))
	}
	for _, p := range Problems(Parts, pkgs) {
		t.Error(p)
	}
}

func TestEachPageExists(t *testing.T) {
	for _, p := range Pages {
		if _, err := os.Stat(filepath.Join(root, p.File())); err != nil {
			t.Errorf("the page %q: %v", p.Name, err)
		}
		owned := slices.ContainsFunc(Parts, func(q Part) bool { return q.Page == p.Name })
		if !owned && len(p.Also) == 0 {
			t.Errorf("the page %q describes no part of the map", p.Name)
		}
		for _, name := range p.Also {
			if !slices.ContainsFunc(Parts, func(q Part) bool { return q.Name == name }) {
				t.Errorf("the page %q describes %q too, and that is no part of the map", p.Name, name)
			}
		}
	}
	// A page that nobody lists is one that nobody finds.
	for _, file := range pages(t) {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		if filepath.Dir(file) == "docs/architecture" && !slices.Contains(forAll, name) && pageNamed(name) == nil {
			t.Errorf("%s is not in Pages (internal/arch/pages.go)", file)
		}
	}
}

// TestEachPageIsOnADiagram holds the C4 levels to Pages: somebody who starts at
// docs/architecture.md and clicks can reach each subsystem. That a click leads
// somewhere, and that a level is opened from above, is for .github/c4 to check.
func TestEachPageIsOnADiagram(t *testing.T) {
	opened := map[string]bool{}
	for _, file := range pages(t) {
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		level := "" // a page has one at most
		for _, d := range mermaid.FindAllString(string(b), -1) {
			if strings.Contains(d, "%% c4: ") {
				level = d
			}
		}
		for _, m := range clicked.FindAllStringSubmatch(level, -1) {
			to, here := strings.CutPrefix(m[1], repo+"/blob/main/")
			if !here {
				to = path.Join(path.Dir(file), to) // of a c4:doc, which stays relative
			}
			opened[to] = true
		}
	}
	for _, p := range Pages {
		// How the repository is built is no part of what runs.
		if p.Name != "building" && !opened[p.File()] {
			t.Errorf("no box of a C4 diagram leads to %s. On the level that it belongs on, give one a click or a c4:doc", p.File())
		}
	}
}

var mermaid = regexp.MustCompile("(?s)```mermaid\n.*?\n```")

// clicked is a click of a C4 diagram, or the second link of a box.
var clicked = regexp.MustCompile(`(?m)^\s*(?:click|%% c4:doc) \w+ "([^"#]+)`)

// TestTheDocsMatchTheMap also writes them, with -update.
func TestTheDocsMatchTheMap(t *testing.T) {
	blocks := 0
	for _, page := range pages(t) {
		b, err := os.ReadFile(filepath.Join(root, page))
		if err != nil {
			t.Fatal(err)
		}
		want, err := Fill(page, string(b), Parts)
		if err != nil {
			t.Errorf("%s: %v", page, err)
			continue
		}
		blocks += len(block.FindAllString(want, -1))
		if want == string(b) {
			continue
		}
		if !*update {
			t.Errorf("%s does not say what internal/arch says. Run: go test ./internal/arch -update", page)
			continue
		}
		if err := os.WriteFile(filepath.Join(root, page), []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if blocks == 0 {
		t.Error("no page in docs/architecture holds an arch block, so nothing was compared")
	}
}

// pages are the docs that may hold a block, from the root.
func pages(t *testing.T) []string {
	t.Helper()
	found := []string{"CLAUDE.md", "docs/architecture.md", "docs/wasm.md", "docs/specs/README.md"}
	more, err := filepath.Glob(filepath.Join(root, "docs/architecture/*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range more {
		found = append(found, "docs/architecture/"+filepath.Base(p))
	}
	return found
}

// small is a map of four parts, for the tests that break it.
func small() []Part {
	return []Part{
		{Name: "base", Layer: Foundations, What: "w", Page: "markup", Dirs: []string{"base"},
			ThirdParty: []string{"example.com/light"}},
		{Name: "core", Layer: Core, What: "w", Page: "markup", Dirs: []string{"."}, Uses: []string{"base"},
			ForTests: []string{"example.com/testing"}},
		{Name: "tools", Layer: Services, What: "w", Page: "markup", Dirs: []string{"tools/..."},
			Uses: []string{"core"}, Powers: []string{"net"},
			Only: []Exception{{Dir: "tools/run", Import: "os/exec", Why: "it runs things"}}},
		{Name: "programs", Layer: Programs, What: "w", Page: "markup", Dirs: []string{"cmd/..."}},
	}
}

// tree is Go files by path, each given as the imports it has.
func tree(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for p, imports := range files {
		src := "package x\n"
		for im := range strings.FieldsSeq(imports) {
			src += "import _ \"" + strings.Replace(im, "~", module, 1) + "\"\n"
		}
		out[p] = &fstest.MapFile{Data: []byte(src)}
	}
	return out
}

func whole() map[string]string {
	return map[string]string{
		"base/a.go":              "strings example.com/light/v2",
		"core.go":                "~/base",
		"core_test.go":           "~/tools/net example.com/testing/x",
		"tools/net/a.go":         "~ net/http net/url",
		"tools/run/a.go":         "os/exec",
		"cmd/app/a.go":           "~ ~/base ~/tools/run example.com/heavy os/exec",
		"vendor/x/a.go":          "example.com/heavy",
		"base/testdata/a.go":     "~/cmd/app",
		".claude/worktrees/a.go": "~/cmd/app",
		"_old/a.go":              "~/cmd/app",
		"base/_a.go":             "~/cmd/app",
		"base/.a.go":             "~/cmd/app",
	}
}

func TestTheCheckCatchesEachKindOfDrift(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string // over whole
		parts func([]Part) []Part
		want  string // in the only problem
		more  bool   // the mistake causes other problems too
	}{
		"nothing wrong": {},
		"an import nobody allowed": {
			files: map[string]string{"tools/net/b.go": "~/base"},
			want:  `tools/net/b.go imports ` + module + `/base, so "tools" uses "base"`,
		},
		"an import in a file that this machine does not build": {
			files: map[string]string{"tools/net/b_js.go": "~/base"},
			want:  `so "tools" uses "base"`,
		},
		"a layer reaching up": {
			parts: func(p []Part) []Part { p[0].Uses = []string{"core"}; return p },
			files: map[string]string{"base/b.go": "~"},
			want:  "a layer above it",
		},
		"a package with no place": {
			files: map[string]string{"fresh/a.go": ""},
			want:  "fresh has no place on the map",
		},
		"a new dependency": {
			files: map[string]string{"base/b.go": "example.com/heavy"},
			want:  "imports example.com/heavy, and the map does not allow",
		},
		"a dependency with a longer name than the allowed one": {
			files: map[string]string{"base/b.go": "example.com/lighter"},
			want:  "imports example.com/lighter",
		},
		"a socket": {
			files: map[string]string{"base/b.go": "net/http"},
			want:  "reaches outside the process",
		},
		"another package using an exception": {
			files: map[string]string{"tools/net/b.go": "os/exec"},
			want:  "tools/net/b.go imports os/exec",
		},
		"a test that imports a program": {
			files: map[string]string{"base/a_test.go": "~/cmd/app"},
			want:  "base/a_test.go imports cmd/app, a program",
		},
		"a dependency that only a test has": {
			files: map[string]string{"base/a_test.go": "example.com/testing"},
			want:  `the map does not allow the tests of "base" that dependency`,
		},
		"a dependency of tests that is gone": {
			files: map[string]string{"core_test.go": ""},
			want:  `the tests of "core" may import example.com/testing and do not`,
		},
		"a dependency of tests in the code": {
			files: map[string]string{"b.go": "example.com/testing"},
			want:  "b.go imports example.com/testing",
		},
		"two parts with one name": {
			parts: func(p []Part) []Part {
				return append(p, Part{Name: "base", Layer: Foundations, What: "w", Page: "markup"})
			},
			want: `two parts named "base"`,
		},
		"a folder in two parts": {
			parts: func(p []Part) []Part { p[1].Dirs = append(p[1].Dirs, "cmd/..."); return p },
			want:  `gives cmd/... to both "core" and "programs"`,
			more:  true,
		},
		"a part with no page": {
			parts: func(p []Part) []Part { p[0].Page = ""; return p },
			want:  `part "base" needs a What and a Page`,
		},
		"a part whose page is not listed": {
			parts: func(p []Part) []Part { p[0].Page = "old"; return p },
			want:  `names the page "old", which is not in Pages`,
		},
		"a part that says nothing": {
			parts: func(p []Part) []Part { p[0].What = ""; return p },
			want:  `part "base" needs a What and a Page`,
		},
		"an exception for another part's folder": {
			parts: func(p []Part) []Part {
				p[1].Only = []Exception{{Dir: "tools/run", Import: "os/exec", Why: "w"}}
				return p
			},
			want: "tools/run, which is not one of its folders",
			more: true,
		},
		"an allowance nobody uses": {
			parts: func(p []Part) []Part { p[2].Uses = append(p[2].Uses, "base"); return p },
			want:  `part "tools" may use "base" and does not`,
		},
		"an exception nobody uses": {
			files: map[string]string{"tools/run/a.go": ""},
			want:  `lets tools/run import os/exec, and it does not`,
		},
		"an exception with no reason": {
			parts: func(p []Part) []Part { p[2].Only[0].Why = ""; return p },
			want:  "does not say why",
		},
		"a folder that is gone": {
			parts: func(p []Part) []Part { p[0].Dirs = append(p[0].Dirs, "old"); return p },
			want:  "names the folder old, which holds no Go package",
		},
		"a part that does not exist": {
			parts: func(p []Part) []Part { p[3].Uses = []string{"nothing"}; return p },
			want:  `uses "nothing", and there is no such part`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			files, parts := whole(), small()
			for p, imports := range tc.files {
				files[p] = imports
			}
			if tc.parts != nil {
				parts = tc.parts(parts)
			}
			pkgs, err := Scan(tree(files))
			if err != nil {
				t.Fatal(err)
			}
			got := Problems(parts, pkgs)
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("a tree that follows its map has problems: %q", got)
				}
				return
			}
			says := func(p string) bool { return strings.Contains(p, tc.want) }
			if !slices.ContainsFunc(got, says) || len(got) > 1 && !tc.more {
				t.Errorf("got %q, want one problem that says %q", got, tc.want)
			}
		})
	}
}

func TestFillWritesABlockAndRefusesABrokenOne(t *testing.T) {
	got, err := Fill("a.md", "before\n<!-- arch:exceptions -->\nold\n<!-- /arch:exceptions -->\nafter", small())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "`tools/run` | `os/exec` | It runs things") ||
		strings.Contains(got, "old") || !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "\nafter") {
		t.Errorf("got %q", got)
	}
	if got, err := Fill("a.md", "<!-- arch:parts --><!-- /arch:parts -->", small()); err != nil || !strings.Contains(got, "**base**") {
		t.Errorf("a new block on one line became %q, %v", got, err)
	}
	for _, bad := range []string{
		"<!-- arch:parts -->\nno end",
		"<!-- arch:parts -->\n<!-- /arch:map -->",
		"<!-- arch:nothing -->\n<!-- /arch:nothing -->",
	} {
		if _, err := Fill("a.md", bad, small()); err == nil {
			t.Errorf("Fill took %q", bad)
		}
	}
}

// The diagram drops an arrow only when the parts still connect another way.
func TestTheDiagramKeepsEveryConnection(t *testing.T) {
	drawn := map[string][]string{}
	for line := range strings.Lines(mapDiagram(Parts)) {
		if f := strings.Fields(line); len(f) == 3 && (f[1] == "-->" || f[1] == "-.->") {
			drawn[f[0]] = append(drawn[f[0]], f[2])
		}
	}
	var reaches func(from, to string) bool
	reaches = func(from, to string) bool {
		return slices.ContainsFunc(drawn[from], func(n string) bool { return n == to || reaches(n, to) })
	}
	nodes := map[string]string{}
	for _, p := range Parts {
		if !onDiagram(p) {
			continue
		}
		if other, ok := nodes[node(p.Name)]; ok {
			t.Errorf("%q and %q are one node", p.Name, other)
		}
		nodes[node(p.Name)] = p.Name
		uses := slices.Clone(p.Uses)
		for _, e := range p.Only {
			if slices.ContainsFunc(Parts, func(q Part) bool { return q.Name == e.Import }) {
				uses = append(uses, e.Import)
			}
		}
		for _, u := range uses {
			if !reaches(node(p.Name), node(u)) {
				t.Errorf("%s uses %s, and the diagram shows no way from one to the other", p.Name, u)
			}
		}
	}
}
