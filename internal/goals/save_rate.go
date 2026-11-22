package goals

import "time"

// A goal file rewritten rewriteWarnWrites times inside rewriteWarnWindow is a
// loop, not work: ordinary running wrote one goal about once every 6 s (316
// writes in 31 min, 2026-11-22), the boot-time loop 6-7 a second. Three a
// second sustained for ten seconds is well above the first and well below the
// second, so a real burst of tool results does not trip it and a loop does
// within seconds.
const (
	rewriteWarnWrites = 30
	rewriteWarnWindow = 10 * time.Second
	rewriteWarnEvery  = time.Minute
)

type rewriteWindow struct {
	start, warned time.Time
	count         int
}

// noteRewrite counts one write of a goal file and names the function that
// asked once the goal has been written too often. The caller holds s.mu.
func (s *Store) noteRewrite(id string) {
	now := time.Now()
	if s.rewrites == nil {
		s.rewrites = map[string]*rewriteWindow{}
	}
	w := s.rewrites[id]
	if w == nil {
		w = &rewriteWindow{start: now}
		s.rewrites[id] = w
	}
	if now.Sub(w.start) > rewriteWarnWindow {
		w.start, w.count = now, 0
	}
	if w.count++; w.count < rewriteWarnWrites || now.Sub(w.warned) < rewriteWarnEvery {
		return
	}
	w.warned = now
	if s.log != nil {
		s.log.Warn("goal file rewritten repeatedly", "module", "goals", "goal_id", id, "writes", w.count,
			"window_ms", now.Sub(w.start).Milliseconds(), "asked_by", savingCaller(),
			"effect", "a writer is saving this goal over and over; each write tells every reader it changed")
	}
}