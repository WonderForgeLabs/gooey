package gooey

import (
	"context"
	"sync"
	"time"
)

// The dispatcher is the marshaling seam between background work and the
// property graph.
//
// Properties are UI-goroutine-confined and unlocked, so nothing outside
// the main loop may Get or Set them. Every async source — a feed fetch,
// an HTTP handler, a remote Temporal activity — therefore has to hand
// its result back to the loop rather than apply it. cmd/reader already
// does this by hand with a results channel; Dispatcher is that pattern
// promoted to the framework so handlers written by the framework (not
// the app) have somewhere to land.
//
// The loop selects on Wake and calls Drain:
//
//	for running {
//	    if needsFrame { needsFrame = false; … }
//	    var again <-chan struct{}
//	    if needsFrame { again = ready } // a closed channel
//	    select {
//	    case <-again:
//	    case <-disp.Wake():
//	        disp.Drain()
//	    case ev := <-events:
//	        comp.Handle(ev)
//	    }
//	}
//
// Frame can ask for another frame. The again case draws it without waiting
// for an event, and input still gets its turn.
//
// Drained funcs run on the loop goroutine, so they may Set freely; the
// Sets mark dependents dirty, the scheduler hook asks for a frame, and
// the next Frame() repaints exactly the components that read them. No
// framework-owned run loop yet — the app still owns its select.

// Dispatcher queues work to run on the UI goroutine. Post is safe from
// any goroutine; Drain must only be called from the UI goroutine.
//
// The queue is unbounded: Post never blocks and never drops, because a
// dropped completion is a permanently stale property, and a blocking
// Post would stall whatever goroutine a handler ran on.
type Dispatcher struct {
	mu    sync.Mutex
	queue []func()
	wake  chan struct{}

	jobs     int           // how many functions Go started are running
	jobsDone chan struct{} // while StopJobs waits: closed when jobs gets to zero
	stopping bool
	ctx      context.Context // the jobs'
	cancel   context.CancelFunc
}

// NewDispatcher creates an empty dispatcher.
func NewDispatcher() *Dispatcher {
	d := &Dispatcher{wake: make(chan struct{}, 1)}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	return d
}

// Go runs job on a goroutine of its own. It is for background work that
// must not outlive the loop, such as a child process. App.Run ends ctx when
// it returns, and waits for job, which has to return soon after. A loop of
// your own calls StopJobs for that.
//
// Work that may end with the process needs no Go. job is not on the UI
// goroutine, so it hands its result over with Post. After StopJobs, Go does
// nothing.
func (d *Dispatcher) Go(job func(ctx context.Context)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopping {
		return
	}
	d.jobs++
	go func() {
		defer func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.jobs--
			if d.jobs == 0 && d.jobsDone != nil {
				close(d.jobsDone)
				d.jobsDone = nil
			}
		}()
		job(d.ctx)
	}()
}

// StopJobs ends the context of every job that Go started, and waits until
// they have returned, for at most timeout. It reports whether they all did.
// Call it once the loop has ended, from any goroutine but a job's own.
func (d *Dispatcher) StopJobs(timeout time.Duration) bool {
	d.mu.Lock()
	d.stopping = true
	d.cancel()
	if d.jobs == 0 {
		d.mu.Unlock()
		return true
	}
	if d.jobsDone == nil {
		d.jobsDone = make(chan struct{})
	}
	done := d.jobsDone
	d.mu.Unlock()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}

// Post queues fn to run on the UI goroutine at the next Drain. Safe to
// call from any goroutine.
func (d *Dispatcher) Post(fn func()) {
	if fn == nil {
		return
	}
	d.mu.Lock()
	d.queue = append(d.queue, fn)
	d.mu.Unlock()
	// A dropped signal cannot lose work: the only way the send fails is
	// that a wake is already pending, and the Drain it triggers takes
	// the whole queue — including this entry.
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Wake receives whenever work has been posted. It is the channel the
// app's main loop selects on.
func (d *Dispatcher) Wake() <-chan struct{} { return d.wake }

// Drain runs every queued func and reports how many ran. Call it only
// from the UI goroutine — the funcs touch properties.
//
// Funcs run with the lock released, so one may Post again (a handler
// chaining another handler); the new work lands in the next Drain
// rather than extending this one, which bounds a single drain.
func (d *Dispatcher) Drain() int {
	d.mu.Lock()
	work := d.queue
	d.queue = nil
	d.mu.Unlock()
	for _, fn := range work {
		fn()
	}
	return len(work)
}

// Pending reports how many funcs are queued. For tests and diagnostics.
func (d *Dispatcher) Pending() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.queue)
}
