package gooey

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ci.yml's `gooey-runner` job is the one check over the runner's builds.
// Those builds are skipped for two reasons: discover decided that the pull
// request changes no file they read, which must pass, and something before
// them failed, which must not. So the gate has to be told the decision,
// and this test runs its script with each outcome.
func TestTheRunnerGateAcceptsASkipOnlyWhenDiscoverDecidedIt(t *testing.T) {
	var wf struct {
		Jobs map[string]struct {
			Needs yaml.Node `yaml:"needs"`
			Steps []struct {
				Env map[string]string `yaml:"env"`
				Run string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFileString(t, ciWorkflow)), &wf); err != nil {
		t.Fatalf("%s: %v", ciWorkflow, err)
	}
	job, ok := wf.Jobs["gooey-runner"]
	if !ok || len(job.Steps) != 1 {
		t.Fatalf("%s: want a gooey-runner job with one step, have %d steps", ciWorkflow, len(job.Steps))
	}
	step := job.Steps[0]

	// Each value the script reads comes from the job it names, and a
	// `needs.x` for a job outside `needs` is empty.
	from := map[string]string{
		"DISCOVER_RESULT": "${{ needs.discover.result }}",
		"RUST_RUNS":       "${{ needs.discover.outputs.rust }}",
		"RUST_RESULT":     "${{ needs.rust.result }}",
		"LINUX_RESULT":    "${{ needs.gooey-linux.result }}",
		"BINARIES_RESULT": "${{ needs.gooey-binaries.result }}",
		"WINDOWS_RESULT":  "${{ needs.gooey-windows.result }}",
		"MACOS_RESULT":    "${{ needs.gooey-macos.result }}",
	}
	for name, want := range from {
		if step.Env[name] != want {
			t.Errorf("%s: the gate's %s is %q, want %q", ciWorkflow, name, step.Env[name], want)
		}
	}
	var needs []string
	if err := job.Needs.Decode(&needs); err != nil {
		t.Fatalf("%s: the gate's needs: %v", ciWorkflow, err)
	}
	for _, name := range []string{"discover", "rust", "gooey-linux", "gooey-binaries", "gooey-windows", "gooey-macos"} {
		if !slices.Contains(needs, name) {
			t.Errorf("%s: gooey-runner does not need %s", ciWorkflow, name)
		}
	}

	const ok5, skip5 = "success success success success success", "skipped skipped skipped skipped skipped"
	for _, c := range []struct {
		name, discover, runs, builds string
		pass                         bool
	}{
		{"everything ran and passed", "success", "true", ok5, true},
		{"no file the builds read changed", "success", "false", skip5, true},
		{"rust failed, so the builds after it were skipped", "success", "true", "failure skipped skipped skipped skipped", false},
		{"rust was cancelled", "success", "true", "cancelled skipped skipped skipped skipped", false},
		{"the Linux build failed", "success", "true", "success failure success success success", false},
		{"the static binaries failed", "success", "true", "success success failure skipped success", false},
		{"the Windows binary does not run", "success", "true", "success success success failure success", false},
		{"the macOS build was cancelled", "success", "true", "success success success success cancelled", false},
		{"the builds were skipped though discover wanted them", "success", "true", skip5, false},
		{"rust failed though discover did not want it", "success", "false", "failure skipped skipped skipped skipped", false},
		{"discover failed, so everything was skipped", "failure", "", skip5, false},
		{"discover failed after it decided", "failure", "false", skip5, false},
		{"discover said nothing", "success", "", skip5, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := strings.Fields(c.builds)
			cmd := exec.Command("bash", "-e", "-c", step.Run)
			cmd.Env = []string{
				"DISCOVER_RESULT=" + c.discover, "RUST_RUNS=" + c.runs,
				"RUST_RESULT=" + b[0], "LINUX_RESULT=" + b[1],
				"BINARIES_RESULT=" + b[2], "WINDOWS_RESULT=" + b[3],
				"MACOS_RESULT=" + b[4],
			}
			out, err := cmd.CombinedOutput()
			if got := err == nil; got != c.pass {
				t.Errorf("the gate passed = %v, want %v (%v)\n%s", got, c.pass, err, out)
			}
		})
	}
}
