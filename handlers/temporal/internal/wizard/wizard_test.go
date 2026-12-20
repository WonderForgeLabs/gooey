package wizard

import (
	"context"
	"strconv"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// newEnv runs the wizard with its slow activities answered at once, so what
// the test checks never depends on how fast the runner is. LoadStageMarkup and
// DescribeChoice run for real: they read the embedded markup and a table.
func newEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(LoadStageMarkup)
	env.RegisterActivity(DescribeChoice)
	env.RegisterActivityWithOptions(func(_ context.Context, req Request) (Validation, error) {
		if req.Tier == "" || req.Region == "" {
			return Validation{Message: "still need a choice"}, nil
		}
		return Validation{OK: true, Message: "ok"}, nil
	}, activity.RegisterOptions{Name: "ValidateRequest"})
	env.RegisterActivityWithOptions(func(context.Context, Request) (Quote, error) {
		return Quote{Estimate: "$1", Lead: "soon"}, nil
	}, activity.RegisterOptions{Name: "PriceRequest"})
	for _, name := range []string{"ReserveCapacity", "ProvisionResource", "NotifyOwner"} {
		env.RegisterActivityWithOptions(func(context.Context, Request, string) (StepResult, error) {
			return StepResult{Detail: "ok"}, nil
		}, activity.RegisterOptions{Name: name})
	}
	return env
}

// ui reads the screen the workflow serves now. It runs in a delayed
// callback, off the test's goroutine, so it reports with Errorf.
func ui(t *testing.T, env *testsuite.TestWorkflowEnvironment) UIState {
	t.Helper()
	var st UIState
	v, err := env.QueryWorkflow(QueryUI)
	if err == nil {
		err = v.Get(&st)
	}
	if err != nil {
		t.Errorf("query: %v", err)
	}
	return st
}

// at sends signal name at time d, as the screen of markup version screen sent it.
func at(env *testsuite.TestWorkflowEnvironment, d time.Duration, name string, screen int, args ...string) {
	payload := append(append([]string{}, args...), strconv.Itoa(screen))
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(name, payload) }, d)
}

// A key pressed on the choose screen after the workflow moved on reaches the
// workflow with the old screen's token. It must not be applied when the
// choose stage listens again (#47).
func TestASignalFromAnOlderScreenIsDropped(t *testing.T) {
	env := newEnv(t)
	at(env, 1*time.Second, SignalChoose, 1, "tier", "small")
	at(env, 2*time.Second, SignalChoose, 1, "region", "us-east")
	at(env, 3*time.Second, SignalContinue, 1) // review is screen 2
	// Pressed on the outgoing choose tree after the swap to review.
	at(env, 4*time.Second, SignalChoose, 1, "region", "eu-west")
	at(env, 5*time.Second, SignalApprove, 1)
	at(env, 6*time.Second, SignalReject, 2) // back to choose, screen 3
	var seen UIState
	env.RegisterDelayedCallback(func() { seen = ui(t, env) }, 7*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 8*time.Second)

	env.ExecuteWorkflow(ProvisionWizard)

	if seen.Stage != stageChoose || seen.Version != 3 {
		t.Fatalf("served stage %q v%d, want %q v3: the stale approve must not provision", seen.Stage, seen.Version, stageChoose)
	}
	if got := seen.Values["Region"]; got != regions["us-east"] {
		t.Fatalf("Region = %q, want %q: the choose sent from screen 1 after the swap was applied", got, regions["us-east"])
	}
	if got := seen.Values["Screen"]; got != "3" {
		t.Fatalf("Screen = %q, want 3", got)
	}
}

// A continue pressed on the choose screen of an earlier round moves nothing,
// though the request is valid: continue is the one signal that moves the stage on.
func TestAContinueFromAnEarlierRoundIsDropped(t *testing.T) {
	env := newEnv(t)
	at(env, 1*time.Second, SignalChoose, 1, "tier", "small")
	at(env, 2*time.Second, SignalChoose, 1, "region", "us-east")
	at(env, 3*time.Second, SignalContinue, 1) // review is screen 2
	at(env, 4*time.Second, SignalReject, 2)   // back to choose, screen 3
	at(env, 5*time.Second, SignalContinue, 1) // from the first round's choose screen
	var seen UIState
	env.RegisterDelayedCallback(func() { seen = ui(t, env) }, 6*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 7*time.Second)

	env.ExecuteWorkflow(ProvisionWizard)

	if seen.Stage != stageChoose || seen.Version != 3 {
		t.Fatalf("served stage %q v%d, want %q v3: the stale continue moved the stage", seen.Stage, seen.Version, stageChoose)
	}
}

// A finish or restart from an older screen leaves the done stage serving. A run
// that closed would answer no later query, so the second read would fail.
func TestAFinishFromAnOlderScreenLeavesTheRunOpen(t *testing.T) {
	env := newEnv(t)
	at(env, 1*time.Second, SignalChoose, 1, "tier", "small")
	at(env, 2*time.Second, SignalChoose, 1, "region", "us-east")
	at(env, 3*time.Second, SignalContinue, 1) // review is screen 2
	at(env, 4*time.Second, SignalApprove, 2)
	var done UIState
	env.RegisterDelayedCallback(func() {
		done = ui(t, env)
		env.SignalWorkflow(SignalFinish, []string{strconv.Itoa(done.Version - 1)})
		env.SignalWorkflow(SignalRestart, []string{strconv.Itoa(done.Version - 1)})
	}, 10*time.Second)
	var seen UIState
	env.RegisterDelayedCallback(func() { seen = ui(t, env) }, 11*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 12*time.Second)

	env.ExecuteWorkflow(ProvisionWizard)

	if done.Stage != stageDone {
		t.Fatalf("served stage %q before the stale signals, want %q", done.Stage, stageDone)
	}
	if seen.Stage != stageDone || seen.Version != done.Version {
		t.Fatalf("served stage %q v%d, want %q v%d: a stale finish or restart was applied", seen.Stage, seen.Version, stageDone, done.Version)
	}
}

// A signal for the screen on show is applied, its token taken off.
func TestASignalFromTheScreenOnShowIsApplied(t *testing.T) {
	env := newEnv(t)
	at(env, 1*time.Second, SignalChoose, 1, "tier", "large")
	var seen UIState
	env.RegisterDelayedCallback(func() { seen = ui(t, env) }, 2*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 3*time.Second)

	env.ExecuteWorkflow(ProvisionWizard)

	if got := seen.Values["Tier"]; got != tiers["large"] {
		t.Fatalf("Tier = %q, want %q", got, tiers["large"])
	}
}

// A run that started before the change reads its signals as it always did:
// no token is expected, and the last argument is never taken off.
func TestARunFromBeforeTheChangeKeepsItsReading(t *testing.T) {
	env := newEnv(t)
	env.OnGetVersion(screenTokens, workflow.DefaultVersion, 1).Return(workflow.DefaultVersion)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChoose, []string{"tier", "medium"}) }, time.Second)
	var seen UIState
	env.RegisterDelayedCallback(func() { seen = ui(t, env) }, 2*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 3*time.Second)

	env.ExecuteWorkflow(ProvisionWizard)

	if got := seen.Values["Tier"]; got != tiers["medium"] {
		t.Fatalf("Tier = %q, want %q", got, tiers["medium"])
	}
}
