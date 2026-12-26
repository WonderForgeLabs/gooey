package gooey

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ci.yml's `rust` job runs on a pull request only when the change touches
// a path its "Decide whether the rust job runs" step's pattern matches.
// The job's tests read files outside hosts/rust (include_str! and
// include_bytes!, paths joined to CARGO_MANIFEST_DIR, the repo paths
// parity.rs reads) and it runs scripts outside it. A path the pattern
// misses is a pull request whose Rust check is skipped and passes: a
// change to the shared gooey:// cases alone would have done that, and so
// would an edit of hosts/registry/cross-check.sh alone.
//
// So the inputs are DISCOVERED, not listed: every string literal in a
// .rs file under hosts/rust that names an existing path outside it
// (resolved from the file's directory, its crate's directory and the
// repo root), and every *.sh the steps of the rust and rust-inputs jobs
// run (rust-inputs and functions build what rust tests with). Each must be a
// path the pattern selects; for a directory, every file in it.

// rustSelector is the `grep -qE` pattern of the step.
var rustSelector = regexp.MustCompile(`grep -qE '([^']+)'`)

// rustLiteral is a Rust string literal with no quote or escape in it.
var rustLiteral = regexp.MustCompile(`"([^"\\\s{}]*/[^"\\\s{}]*)"`)

func rustJobSelector(t *testing.T) *regexp.Regexp {
	t.Helper()
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFileString(t, ciWorkflow)), &wf); err != nil {
		t.Fatalf("%s: %v", ciWorkflow, err)
	}
	for _, job := range wf.Jobs {
		for _, s := range job.Steps {
			if s.Name != "Decide whether the rust job runs" {
				continue
			}
			m := rustSelector.FindStringSubmatch(s.Run)
			if m == nil {
				t.Fatalf("%s: the step %q has no grep -qE '…' pattern", ciWorkflow, s.Name)
			}
			re, err := regexp.Compile(m[1])
			if err != nil {
				t.Fatalf("%s: the rust selector does not compile: %v", ciWorkflow, err)
			}
			return re
		}
	}
	t.Fatalf("%s: no step named \"Decide whether the rust job runs\"", ciWorkflow)
	return nil
}

// rustJobScripts are the *.sh paths the steps of the rust job, and of the
// jobs that build its inputs, run.
func rustJobScripts(t *testing.T) []string {
	t.Helper()
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFileString(t, ciWorkflow)), &wf); err != nil {
		t.Fatalf("%s: %v", ciWorkflow, err)
	}
	// A path with a directory: a bare "build.sh" is prose in an echo.
	script := regexp.MustCompile(`[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+\.sh\b`)
	var out []string
	for _, name := range []string{"rust-inputs", "functions", "rust"} {
		job, ok := wf.Jobs[name]
		if !ok {
			t.Fatalf("%s: no %s job", ciWorkflow, name)
		}
		for _, s := range job.Steps {
			out = append(out, script.FindAllString(s.Run, -1)...)
		}
	}
	return out
}

// crateDir is the nearest directory at or above dir with a Cargo.toml.
func crateDir(dir string) string {
	for d := dir; d != "." && d != "/"; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "Cargo.toml")); err == nil {
			return d
		}
	}
	return dir
}

// rustInputs are the repo-relative paths outside hosts/rust that a
// string literal in a .rs file under it names.
func rustInputs(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	err := filepath.WalkDir("hosts/rust", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "target" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".rs") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dir := filepath.Dir(p)
		for _, m := range rustLiteral.FindAllStringSubmatch(string(src), -1) {
			lit := m[1]
			if strings.Trim(lit, "./") == "" {
				// "../../..": a base that a path is joined to, not a path.
				continue
			}
			if strings.HasPrefix(lit, "/") {
				// concat!(env!("CARGO_MANIFEST_DIR"), "/../…").
				if !strings.HasPrefix(lit, "/..") {
					continue
				}
				lit = lit[1:]
			}
			for _, base := range []string{dir, crateDir(dir), "."} {
				q := filepath.ToSlash(filepath.Clean(filepath.Join(base, lit)))
				if q == "." || q == ".." || strings.HasPrefix(q, "../") || q == "hosts/rust" || strings.HasPrefix(q, "hosts/rust/") {
					continue
				}
				if _, err := os.Stat(q); err == nil {
					seen[q] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for p := range seen {
		out = append(out, p)
	}
	return out
}

// filesUnder is p itself for a file, and every file under p for a
// directory, skipping build output and dot directories.
func filesUnder(t *testing.T, p string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && q != p && (d.Name() == "target" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			out = append(out, filepath.ToSlash(q))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheRustJobRunsForEveryFileItReadsOutsideItsTree(t *testing.T) {
	selector := rustJobSelector(t)
	inputs := append(rustInputs(t), rustJobScripts(t)...)

	// Inputs the discovery must find, or it has stopped seeing them and
	// the check below passes on nothing.
	for _, want := range []string{
		"markup/testdata/gooey-sources.json",
		"hosts/packs/testdata/parity-page.txt",
		"handlers/str/testdata/parity.json",
		"hosts/registry/cross-check.sh",
		"hosts/packs/build.sh",
		"hosts/player/build.sh",
	} {
		found := false
		for _, p := range inputs {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Errorf("the discovery did not find %s among %v", want, inputs)
		}
	}

	for _, p := range inputs {
		for _, f := range filesUnder(t, p) {
			if !selector.MatchString(f) {
				t.Errorf("%s: the rust job reads %s (from %s), but a pull request that changes only it skips the job; "+
					"add its directory to the \"Decide whether the rust job runs\" pattern and the comment above it",
					ciWorkflow, f, path.Clean(p))
			}
		}
	}
}
