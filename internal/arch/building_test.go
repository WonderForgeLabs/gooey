package arch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func init() {
	generated["ci"] = func(string) (string, error) {
		var b strings.Builder
		b.WriteString("\n| Job | What it proves |\n|---|---|\n")
		for _, j := range ciJobs {
			name := "`" + j.name + "`"
			if j.required {
				name = "**" + name + "**"
			}
			fmt.Fprintf(&b, "| %s | %s |\n", name, upperFirst(j.proves))
		}
		b.WriteString("\n")
		return b.String(), nil
	}
}

// ciJobs are the jobs of .github/workflows/ci.yml. GitHub's settings, which no
// file here holds, say which ones a merge needs. No test can read
// them, so change required here when they change.
var ciJobs = []struct {
	name, proves string
	required     bool
}{
	{name: "discover", proves: "every Go file is formatted. It finds the modules and says whether the Rust jobs are needed"},
	{name: "test", proves: "every module builds, vets and passes its tests, with the race detector where another program's goroutines come in. `apps/*` are vetted, not tested"},
	{name: "modules", required: true, proves: "`discover` and `test` passed, and not over an empty list"},
	{name: "contract", required: true, proves: "`proto/` is sound and breaks no client, the generated code and `grpc/web/page` match their sources, the page works in Chrome, and the diagrams in `docs` can be read and lead to each other"},
	{name: "rust-inputs", proves: "the WebAssembly player and packs build, and so does the page for the desktop window"},
	{name: "functions", proves: "the same pack builds in Go, Rust, TypeScript, Python and C#. `rust` and `gooey-linux` call each one"},
	{name: "rust", proves: "the host runs them: its tests, the grant policy, a pack pulled from a registry, and functions called over HTTP"},
	{name: "gooey-linux", proves: "the desktop program builds and passes its tests in real windows on Linux"},
	{name: "gooey-binaries", proves: "the console program for Linux and the one for Windows build, from one machine"},
	{name: "gooey-windows", proves: "that program runs on Windows, and a window shows what the console shows"},
	{name: "gooey-macos", proves: "the program builds and runs on macOS"},
	{name: "gooey-runner", proves: "the Rust jobs passed, or were skipped because nothing they build from changed"},
	{name: "packs-publish", proves: "nothing: on `main` it puts the packs on GitHub's registry"},
	{name: "image", required: true, proves: "the container image builds. On `main` it is published"},
}

var ciJob = regexp.MustCompile(`(?m)^  ([a-z][a-z-]*):$`)

func TestTheTableNamesEachCIJob(t *testing.T) {
	src, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, jobs, ok := strings.Cut(string(src), "\njobs:\n")
	if !ok {
		t.Fatal("ci.yml has no jobs")
	}
	in := map[string]bool{}
	for _, m := range ciJob.FindAllStringSubmatch(jobs, -1) {
		in[m[1]] = true
	}
	if len(in) < 5 {
		t.Fatalf("found only the jobs %v, so this no longer reads ci.yml", in)
	}
	for _, j := range ciJobs {
		if !in[j.name] {
			t.Errorf("ci.yml has no job %s", j.name)
		}
		delete(in, j.name)
	}
	for name := range in {
		t.Errorf("ci.yml has the job %s, and docs/architecture/building.md does not say what it proves", name)
	}
}
