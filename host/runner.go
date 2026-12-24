package host

import "sync"

// Runner runs argv in dir on the host, attached to the host's terminal,
// and waits for it. It returns the child's exit code. dir is an absolute
// path in the module's file system.
type Runner func(dir string, argv []string) (code int, err error)

var (
	runnerMu sync.RWMutex
	runner   Runner
)

// SetRunner registers the function a wasip1 Run calls. The player
// component registers the host's process import here. A nil runner means
// the host grants no process launching. A native build ignores it.
func SetRunner(r Runner) {
	runnerMu.Lock()
	defer runnerMu.Unlock()
	runner = r
}

func currentRunner() Runner {
	runnerMu.RLock()
	defer runnerMu.RUnlock()
	return runner
}
