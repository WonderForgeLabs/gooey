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
	// waiting is each call that has no answer yet. A goroutine asks for
	// answers exactly while it holds one.
	waiting map[uint64]waiting
	// started counts the calls that started.
	started uint64
	// answered is, for a target that calls are running for, the last
	// started of those that were answered.
	answered map[any]uint64
}

// waiting is a call that is running.
type waiting struct {
	// target is the property its answer goes to, and nth which call it is.
	target any
	nth    uint64
	done   func(Value, error)
}

// hostEvents is each host's events, for the run. A call started by a page
// that has since been loaded again still answers, into the old page.
var hostEvents = map[Host]*events{}

func eventsOf(h Host) *events {
	e, ok := hostEvents[h]
	if !ok {
		e = &events{h: h, waiting: map[uint64]waiting{}, answered: map[any]uint64{}}
		hostEvents[h] = e
	}
	return e
}

// start starts a call for target. done gets its answer: at once when it
// does not start, or else later, on another goroutine, unless a call for
// the same target that started after it was answered before it: calls end
// in any order, and the target keeps the answer to the last thing asked.
func (e *events) start(id, fn string, args []Value, target any, done func(Value, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	call, err := e.h.Start(id, fn, args)
	if err != nil {
		done(Value{}, err)
		return
	}
	e.started++
	e.waiting[call] = waiting{target: target, nth: e.started, done: done}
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
		w, ok := e.waiting[f.Call]
		if !ok {
			continue
		}
		delete(e.waiting, f.Call)
		if w.nth > e.answered[w.target] {
			e.answered[w.target] = w.nth
			w.done(f.Value, f.Err)
		}
	}
	if len(e.waiting) == 0 {
		clear(e.answered)
	}
	return len(e.waiting) > 0
}
