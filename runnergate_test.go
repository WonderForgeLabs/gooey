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
		"DISCOVER_RESULT":  "${{ needs.discover.result }}",
		"RUST_RUNS":        "${{ needs.discover.outputs.rust }}",
		"INPUTS_RESULT":    "${{ needs.rust-inputs.result }}",
		"FUNCTIONS_RESULT": "${{ needs.functions.result }}",
		"RUST_RESULT":      "${{ needs.rust.result }}",
		"LINUX_RESULT":     "${{ needs.gooey-linux.result }}",
		"BINARIES_RESULT":  "${{ needs.gooey-binaries.result }}",
		"WINDOWS_RESULT":   "${{ needs.gooey-windows.result }}",
		"MACOS_RESULT":     "${{ needs.gooey-macos.result }}",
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
	for _, name := range []string{"discover", "rust-inputs", "functions", "rust", "gooey-linux", "gooey-binaries", "gooey-windows", "gooey-macos"} {
		if !slices.Contains(needs, name) {
			t.Errorf("%s: gooey-runner does not need %s", ciWorkflow, name)
		}
	}

	const ok7, skip7 = "success success success success success success success", "skipped skipped skipped skipped skipped skipped skipped"
	for _, c := range []struct {
		name, discover, runs, builds string
		pass                         bool
	}{
		{"everything ran and passed", "success", "true", ok7, true},
		{"no file the builds read changed", "success", "false", skip7, true},
		{"the inputs failed, so the builds after them were skipped", "success", "true", "failure skipped skipped skipped skipped skipped success", false},
		{"the inputs were cancelled", "success", "true", "cancelled skipped skipped skipped skipped skipped success", false},
		{"the inputs failed on their own", "success", "true", "failure success success success success success success", false},
		{"the Rust tests failed beside the builds", "success", "true", "success failure success success success success success", false},
		{"the Rust tests were cancelled", "success", "true", "success cancelled success success success success success", false},
		{"the five packs failed, so the tests that call them were skipped", "success", "true", "success skipped skipped success success success failure", false},
		{"the five packs were cancelled", "success", "true", "success skipped skipped success success success cancelled", false},
		{"the Linux build failed", "success", "true", "success success failure success success success success", false},
		{"the static binaries failed", "success", "true", "success success success failure skipped success success", false},
		{"the Windows binary does not run", "success", "true", "success success success success failure success success", false},
		{"the macOS build was cancelled", "success", "true", "success success success success success cancelled success", false},
		{"the builds were skipped though discover wanted them", "success", "true", skip7, false},
		{"the inputs failed though discover did not want them", "success", "false", "failure skipped skipped skipped skipped skipped skipped", false},
		{"discover failed, so everything was skipped", "failure", "", skip7, false},
		{"discover failed after it decided", "failure", "false", skip7, false},
		{"discover said nothing", "success", "", skip7, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := strings.Fields(c.builds)
			cmd := exec.Command("bash", "-e", "-c", step.Run)
			cmd.Env = []string{
				"DISCOVER_RESULT=" + c.discover, "RUST_RUNS=" + c.runs,
				"INPUTS_RESULT=" + b[0], "RUST_RESULT=" + b[1],
				"LINUX_RESULT=" + b[2], "BINARIES_RESULT=" + b[3],
				"WINDOWS_RESULT=" + b[4], "MACOS_RESULT=" + b[5],
				"FUNCTIONS_RESULT=" + b[6],
			}
			out, err := cmd.CombinedOutput()
			if got := err == nil; got != c.pass {
				t.Errorf("the gate passed = %v, want %v (%v)\n%s", got, c.pass, err, out)
			}
		})
	}
}
