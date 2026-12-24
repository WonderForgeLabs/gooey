package term

import (
	"strings"
	"testing"
	"time"
)

// sixelFrom can only tell tmux from another terminal if the probe asks for
// XTVERSION, and the reply to it is only read before DA1's. A Detect that
// drops the query or sends it after DA1 makes tmux's sixel answer count
// again.
func TestDetectAsksXTVERSIONBeforeDA1(t *testing.T) {
	master, slave := openPTY(t)
	s := FromFile(slave)
	done := make(chan Caps, 1)
	go func() {
		caps, _ := s.Detect()
		done <- caps
	}()

	master.SetReadDeadline(time.Now().Add(3 * time.Second))
	var sent []byte
	buf := make([]byte, 256)
	for !strings.Contains(string(sent), "\x1b[c") {
		n, err := master.Read(buf)
		if err != nil {
			t.Fatalf("probe never sent DA1; got %q: %v", sent, err)
		}
		sent = append(sent, buf[:n]...)
	}
	xt := strings.Index(string(sent), xtversionQuery)
	da1 := strings.Index(string(sent), "\x1b[c")
	if xt < 0 || xt > da1 {
		t.Errorf("XTVERSION must be sent before DA1; probe sent %q", sent)
	}

	master.Write([]byte("\x1bP>|tmux 3.4\x1b\\\x1b[?1;2;4c"))
	select {
	case caps := <-done:
		if caps.Sixel {
			t.Error("tmux's DA1 sixel attribute was trusted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Detect did not return after DA1")
	}
	s.Restore()
}
