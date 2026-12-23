//go:build !wasip1

// The lifecycle tests need pipes and ptys, which WASI does not have.

package term

import (
	"os"
	"testing"
	"time"
)

// The invariant this package now guarantees:
//
//	no Screen teardown leaves a goroutine reading the terminal.
//
// It held for nothing before: the ioctls behind Raw and Size went
// through os.File.Fd(), which puts the file back in blocking mode and
// unregisters it from the runtime poller, and a Read pending on such a
// file cannot be cancelled by Close. Every decoder outlived its Screen.

// TestRestoreJoinsDecoder is the invariant itself, on a plain pipe so it
// runs anywhere: a decoder is started, genuinely blocked in Read, and
// Restore must not return until it is dead.
func TestRestoreJoinsDecoder(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := FromFile(r)
	evs := s.Events(4)

	// Prove the reader is actually parked in Read before tearing down —
	// a join that races startup would pass without testing anything.
	w.Write([]byte("x"))
	select {
	case ev := <-evs:
		if !ev.IsKey() || ev.Key.Rune != 'x' {
			t.Fatalf("decoder delivered %+v, want rune x", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("decoder never delivered the first byte")
	}
	time.Sleep(50 * time.Millisecond) // back in a blocking Read

	done := make(chan struct{})
	go func() { s.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(DecoderTimeout + time.Second):
		t.Fatal("Restore never returned: the decoder outlived the Screen")
	}
	if s.DecoderLeaked() {
		t.Error("Restore timed out joining the decoder")
	}
}

// A decoder blocked on SENDING an event must not wedge teardown either.
// This is the case the demo browser hit: the reader flushes what it had
// buffered on the way out, and nobody is left to receive it.
func TestRestoreJoinsDecoderWithUnreadEvents(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := FromFile(r)
	s.Events(1) // buffer of one, deliberately never read from
	w.Write([]byte("abcdefgh"))
	time.Sleep(50 * time.Millisecond)

	done := make(chan struct{})
	go func() { s.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(DecoderTimeout + time.Second):
		t.Fatal("Restore wedged on a decoder blocked sending events")
	}
	if s.DecoderLeaked() {
		t.Error("decoder leaked: teardown did not drain the event channel")
	}
}

// Events returns one channel per Screen: two decoders on one tty would
// split the keystrokes between them.
func TestEventsIsSingular(t *testing.T) {
	r, w, _ := os.Pipe()
	defer w.Close()
	s := FromFile(r)
	if a, b := s.Events(4), s.Events(4); a != b {
		t.Error("Events started a second decoder on the same tty")
	}
	s.Restore()
}
