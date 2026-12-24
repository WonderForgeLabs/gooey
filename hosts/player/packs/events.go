package packs

import (
	"sync"
	"time"
)

// finishedPoll is how often the player asks for the event calls that
// ended, while one is running. The host cannot call the player, so the
// player asks.
const finishedPoll = 20 * time.Millisecond

// events is one host's event calls that are running.
type events struct {
	h  Host
	mu sync.Mutex
	// waiting is what to do with each call's answer. A goroutine asks for
	// answers exactly while it holds one.
	waiting map[uint64]func(Value, error)
}

// hostEvents is each host's events, for the run. A call started by a page
// that has since been loaded again still answers, into the old page.
var hostEvents = map[Host]*events{}

func eventsOf(h Host) *events {
	e, ok := hostEvents[h]
	if !ok {
		e = &events{h: h, waiting: map[uint64]func(Value, error){}}
		hostEvents[h] = e
	}
	return e
}

// start starts a call. done gets its answer: at once when it does not
// start, or else later, on another goroutine.
func (e *events) start(id, fn string, args []Value, done func(Value, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	call, err := e.h.Start(id, fn, args)
	if err != nil {
		done(Value{}, err)
		return
	}
	e.waiting[call] = done
	if len(e.waiting) == 1 {
		go e.poll()
	}
}

// poll hands out answers until no call is running.
func (e *events) poll() {
	for {
		time.Sleep(finishedPoll)
		if !e.deliver() {
			return
		}
	}
}

// deliver hands out the answers that came and reports whether a call is
// still running.
func (e *events) deliver() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, f := range e.h.Finished() {
		if done, ok := e.waiting[f.Call]; ok {
			delete(e.waiting, f.Call)
			done(f.Value, f.Err)
		}
	}
	return len(e.waiting) > 0
}
