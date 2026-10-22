package procspawn

import (
	"path/filepath"
	"sync/atomic"
	"time"
)

// Event describes one spawn or exit. It never carries arguments, environment
// or output, only what identifies the process and how it ended.
type Event struct {
	Phase      string // "spawned", "spawn_failed", "exited"
	Method     string // "posix_spawn" on darwin
	Executable string // base name only
	Argc       int
	Pid        int
	Setpgid    bool
	ExitCode   int
	Signaled   bool
	Elapsed    time.Duration
	Err        string
}

var observer atomic.Pointer[func(Event)]

// SetObserver installs the process-wide spawn observer. nil removes it.
func SetObserver(fn func(Event)) {
	if fn == nil {
		observer.Store(nil)
		return
	}
	observer.Store(&fn)
}

func observe(e Event) {
	if fn := observer.Load(); fn != nil {
		e.Executable = filepath.Base(e.Executable)
		(*fn)(e)
	}
}
