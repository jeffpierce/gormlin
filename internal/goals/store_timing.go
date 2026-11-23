package goals

import (
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowGoalOp is how long a goal file load or save may take before it is
// reported. A goal body can reach 10 MB (accounting and repairs). While one
// runs, only other writers of that goal wait for it (goal_locks.go).
const slowGoalOp = 250 * time.Millisecond

// noteSlow reports a goal file load or save that took slowGoalOp or longer.
// extra are further key/value pairs for the line. Waiting for and holding a
// goal's lock is reported separately, as "goal store lock slow".
func (s *Store) noteSlow(op string, goalID seam.OpaqueID, bytes int, took time.Duration, extra ...any) {
	if s == nil || s.log == nil || took < slowGoalOp {
		return
	}
	attrs := []any{"module", "goals", "op", op, "goal_id", goalID, "bytes", bytes, "took_ms", took.Milliseconds(),
		"asked_by", goalStoreCaller(), "effect", "this goal's other writers wait for it; no other goal does"}
	s.log.Info("goal store slow", append(attrs, extra...)...)
}

// goalStoreCaller names the first function above the store's own load and
// save helpers. It runs only on the slow path.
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
			strings.HasSuffix(name, ".mutate"), strings.Contains(name, ".func"):
			if !more {
				return "unknown"
			}
			continue
		}
		return name
	}
}
