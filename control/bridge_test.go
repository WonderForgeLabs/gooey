package control

import (
	"errors"
	"testing"
	"time"
)

// A round nothing will run ends with the channel given to Until.
func TestUntilEndsAWaitingRound(t *testing.T) {
	ended := make(chan struct{})
	posted := make(chan struct{}, 2)
	b := NewBridge(func(func()) { posted <- struct{}{} }, time.Minute).Until(ended)
	done := make(chan error, 1)
	go func() { done <- b.Do(func() error { return nil }) }()
	<-posted
	close(ended)
	select {
	case err := <-done:
		if !errors.Is(err, ErrEnded) {
			t.Fatalf("Do = %v, want ErrEnded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Do is still waiting after its end")
	}
}

// Without Until a round the UI goroutine never runs is a *TimeoutError.
func TestARoundNobodyRunsTimesOut(t *testing.T) {
	err := NewBridge(func(func()) {}, 10*time.Millisecond).Do(func() error { return nil })
	if _, ok := errors.AsType[*TimeoutError](err); !ok {
		t.Fatalf("Do = %v, want a *TimeoutError", err)
	}
}
