package goals

import (
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowGoalOp is how long a goal file load, save or lock wait may take before
// it is reported. A goal body can reach 10 MB (accounting and repairs), and
// every one of those operations runs under, or waits for, Store.mu, which
// every goal reader and writer shares.
const slowGoalOp = 250 * time.Millisecond

// noteSlow warns when an operation on a goal file waited for Store.mu, held
// it, or ran longer than slowGoalOp. wait is the time spent waiting for the
// lock and hold the time spent with it (or, for load and save called under
// it, the whole call). extra are further key/value pairs for the line.
func (s *Store) noteSlow(op string, goalID seam.OpaqueID, bytes int, wait, hold time.Duration, extra ...any) {
	if s == nil || s.log == nil || (wait < slowGoalOp && hold < slowGoalOp) {
		return
	}
	attrs := []any{"module", "goals", "op", op, "goal_id", goalID, "bytes", bytes, "wait_ms", wait.Milliseconds(), "hold_ms", hold.Milliseconds(),
		"asked_by", goalStoreCaller(), "effect", "readers and writers of every goal queue behind Store.mu while this runs"}
	s.log.Info("goal store slow", append(attrs, extra...)...)
}

// goalStoreCaller names the first function above the store's own load, save
// and lock helpers. It runs only on the slow path.
func goalStoreCaller() string {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		name := frame.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		switch {
		case name == "", strings.HasSuffix(name, ".noteSlow"), strings.HasSuffix(name, ".load"), strings.HasSuffix(name, ".save"),
			strings.HasSuffix(name, ".loadShared"), strings.HasSuffix(name, ".mutate"), strings.Contains(name, ".func"), strings.HasSuffix(name, ".readJobShared"):
			if !more {
				return "unknown"
			}
			continue
		}
		return name
	}
}
