package arch

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// Every link between the docs leads somewhere, to the heading that it names.
func TestTheDocsLinkToWhatIsThere(t *testing.T) {
	n, broken := brokenLinks(t, os.DirFS(root))
	if n < 300 {
		t.Fatalf("found %d links in the docs, so the search is broken", n)
	}
	for _, b := range broken {
		t.Error(b)
	}
}

func TestTheLinkCheckCatchesABrokenOne(t *testing.T) {
	tree := func(link string) fs.FS {
		return fstest.MapFS{
			"README.md": {Data: []byte("a [link](" + link + ") and\n```\n[no](link)\n```\n and `[no](link)`")},
			"docs/a.md": {Data: []byte("# One page\n\n## `Code`, and *more*: \"it\"\n## Twice\n## Twice\n```sh\n# not a heading\n```\n")},
		}
	}
	for link, ok := range map[string]bool{
		"docs/a.md": true, "docs": true, "https://example.com/x": true,
		"docs/a.md#one-page": true, "docs/a.md#code-and-more-it": true, "docs/a.md#twice-1": true,
		"docs/b.md": false, "docs/a.md#two": false, "#here": false, "docs/a.md#not-a-heading": false,
		"docs/a.md#twice-2": false,
	} {
		n, broken := brokenLinks(t, tree(link))
		if n != 1 || (len(broken) == 0) != ok {
			t.Errorf("%s: %d links, broken: %q", link, n, broken)
		}
	}
}

var (
	mdLink  = regexp.MustCompile(`\]\(([^()\s]+(?:\([^()\s]*\))?)\)`)
	mdCode  = regexp.MustCompile("`[^`]*`")
	heading = regexp.MustCompile(`^#{1,6} (.*)$`)
	notSlug = regexp.MustCompile(`[^\p{L}\p{N}_ -]`)
	inLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// brokenLinks reads the README, CLAUDE.md files and everything in docs.
func brokenLinks(t *testing.T, fsys fs.FS) (links int, broken []string) {
	t.Helper()
	anchors := map[string]map[string]bool{}
	anchorsOf := func(file string) map[string]bool {
		if anchors[file] == nil {
			src, err := fs.ReadFile(fsys, file)
			if err != nil {
				t.Fatal(err)
			}
			anchors[file] = headings(string(src))
		}
		return anchors[file]
	}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n := d.Name(); d.IsDir() {
			if p != "." && (n[0] == '.' || n == "vendor" || n == "node_modules" || n == "target") {
				return fs.SkipDir
			}
			return nil
		}
		if p != "README.md" && path.Base(p) != "CLAUDE.md" && (!strings.HasPrefix(p, "docs/") || path.Ext(p) != ".md") {
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		prose(string(src), func(line int, text string) {
			for _, m := range mdLink.FindAllStringSubmatch(mdCode.ReplaceAllString(text, "``"), -1) {
				links++
				to := m[1]
				if strings.Contains(to, ":") {
					continue // another site
				}
				file, anchor, _ := strings.Cut(to, "#")
				target := p
				if file != "" {
					target = path.Join(path.Dir(p), file)
				}
				at := fmt.Sprintf("%s:%d links to %s", p, line, to)
				info, err := fs.Stat(fsys, target)
				switch {
				case strings.HasPrefix(target, "../"):
					broken = append(broken, at+", outside the repository")
				case err != nil:
					broken = append(broken, at+", and there is no such file")
				case anchor != "" && !info.IsDir() && path.Ext(target) == ".md" && !anchorsOf(target)[anchor]:
					broken = append(broken, at+", and no heading there has that name")
				}
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return links, broken
}

// prose calls fn with each line of doc that is not in a code block.
func prose(doc string, fn func(line int, text string)) {
	fence, n := "", 0
	for line := range strings.Lines(doc) {
		n++
		line = strings.TrimRight(line, "\n")
		if s := strings.TrimLeft(line, " >"); strings.HasPrefix(s, "```") {
			marks := s[:len(s)-len(strings.TrimLeft(s, "`"))]
			if fence == "" {
				fence = marks
			} else if strings.HasPrefix(marks, fence) {
				fence = ""
			}
			continue
		}
		if fence == "" {
			fn(n, line)
		}
	}
}

// headings are the names that GitHub gives the headings of doc.
func headings(doc string) map[string]bool {
	out, seen := map[string]bool{}, map[string]int{}
	prose(doc, func(_ int, line string) {
		m := heading.FindStringSubmatch(line)
		if m == nil {
			return
		}
		text := inLink.ReplaceAllString(m[1], "$1")
		slug := strings.ReplaceAll(notSlug.ReplaceAllString(strings.ToLower(strings.TrimSpace(text)), ""), " ", "-")
		if n := seen[slug]; n > 0 {
			out[fmt.Sprintf("%s-%d", slug, n)] = true
		} else {
			out[slug] = true
		}
		seen[slug]++
	})
	return out
}
