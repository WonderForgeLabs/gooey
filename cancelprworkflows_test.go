package gooey

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Closing a PR cancels its unfinished runs, but never one that runs Claude and
// never the cancelling run itself.
//
// cancel-pr-workflows.yml knows those by display name, so a new Claude
// workflow, or a renamed one, would be cancelled mid-answer with nothing red to
// show for it. This checks the list against the workflows that exist.
func TestPRCloseLeavesClaudeRunsAlone(t *testing.T) {
	const canceller = ".github/workflows/cancel-pr-workflows.yml"

	m := regexp.MustCompile(`(?s)SKIP_WORKFLOWS=\((.*?)\n\s*\)`).FindStringSubmatch(readFileString(t, canceller))
	if m == nil {
		t.Fatalf("%s has no SKIP_WORKFLOWS list", canceller)
	}
	skipped := map[string]bool{}
	for _, q := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(m[1], -1) {
		skipped[q[1]] = true
	}

	files, err := filepath.Glob(".github/workflows/*.y*ml") // GitHub runs .yml and .yaml
	if err != nil {
		t.Fatalf("globbing workflows: %v", err)
	}
	workflowName := regexp.MustCompile(`(?m)^name:[ \t]*(.+?)[ \t]*$`)
	claude := 0
	for _, f := range files {
		body := readFileString(t, f)
		// ci-kit's claude-review runs the same action, one level down.
		runsClaude := strings.Contains(body, "uses: anthropics/claude-code-action@") ||
			strings.Contains(body, "uses: WonderForgeLabs/ci-kit/claude-review@")
		if runsClaude {
			claude++
		}
		if !runsClaude && f != canceller {
			continue
		}
		n := workflowName.FindStringSubmatch(body)
		if n == nil {
			t.Errorf("%s has no name:, so SKIP_WORKFLOWS can't list it", f)
			continue
		}
		if name := strings.Trim(n[1], `"'`); !skipped[name] {
			t.Errorf("%s: %q is missing from SKIP_WORKFLOWS in %s, so closing a PR "+
				"would cancel it", f, name, canceller)
		}
	}
	if claude == 0 {
		t.Fatal("no workflow runs claude-code-action; this test checked nothing")
	}
}
