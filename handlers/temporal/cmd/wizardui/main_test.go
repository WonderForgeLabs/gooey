package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	temporalhandlers "github.com/WonderForgeLabs/gooey/handlers/temporal"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"go.temporal.io/sdk/client"
)

// signals records each signal's payload. Only SignalWorkflow is called; the
// embedded nil Client panics on anything else.
type signals struct {
	client.Client
	mu   sync.Mutex
	sent [][]string
}

func (f *signals) SignalWorkflow(_ context.Context, _, _, _ string, arg any) error {
	payload, _ := arg.([]string)
	f.mu.Lock()
	f.sent = append(f.sent, payload)
	f.mu.Unlock()
	return nil
}

func (f *signals) first() ([]string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		return nil, false
	}
	return f.sent[0], true
}

const tokenPage = `<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:wf="gooey.dev/handlers/temporal/workflow">
  <Button Content="approve" Click="{{wf:Signal ` + "`approve`" + ` .Screen | into .Echo}}"/>
</Gooey>`

func served(version int, screen string) uiState {
	return uiState{Version: version, Stage: "review", Markup: tokenPage, Values: map[string]string{"Screen": screen}}
}

// A key pressed on the outgoing tree after a swap sends that tree's screen
// token, not the new one: the workflow drops a signal by that token (#47).
// It holds because each version's tree gets sources of its own (`tree`).
func TestAKeyOnTheOutgoingScreenSendsItsOwnToken(t *testing.T) {
	f := &signals{}
	markup.RegisterHandlers(temporalhandlers.WorkflowURI, temporalhandlers.NewWorkflowUI(f, "wizard-test"))
	t.Cleanup(func() { markup.RegisterHandlers(temporalhandlers.WorkflowURI, nil) })

	s := &session{cur: uiState{Version: -1}, echo: prop.NewSource("")}
	s.app = gooey.NewApp(s)
	first, err := s.tree(served(1, "1"))
	if err != nil {
		t.Fatal(err)
	}
	outgoing := gooey.NewComposer(first, 60, 4)
	if err := s.apply(served(2, "2")); err != nil {
		t.Fatal(err)
	}

	if !outgoing.HandleKey(input.Named(input.KeyEnter)) {
		t.Fatal("enter did not reach the outgoing tree's button")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if payload, ok := f.first(); ok {
			if len(payload) == 0 || payload[len(payload)-1] != "1" {
				t.Fatalf("payload %q, want it to end with the outgoing screen's token 1", payload)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the key sent no signal")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
