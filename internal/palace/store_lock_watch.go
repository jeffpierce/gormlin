package palace

// store_lock_watch.go — how long the Store lock is held, measured where the
// big holders take it (gormlin_bugs:580; levels per jeff:215). One hold over
// 2 s is DEBUG. Consecutive holds over 2 s are a streak: its 3rd hold, or the
// first hold after it has lasted 30 s, is one WARN naming the operation and the
// database (this is about to break: every Palace caller queues behind it), and
// the next hold under 2 s ends the streak with one INFO. A streak that never
// reached its WARN ends silently.

import (
	"log/slog"
	"sync"
	"time"
)

const (
	storeLockSlowHold    = 2 * time.Second
	storeLockStreakHolds = 3
	storeLockStreakAge   = 30 * time.Second
)

type storeLockWatch struct {
	mu                   sync.Mutex
	holds                int
	started              time.Time
	longest              time.Duration
	longestOp, longestDB string
	warned               bool
}

// storeLockHold is one timed hold of s.mu.
type storeLockHold struct {
	s            *Store
	op, database string
	at           time.Time
}

// lockFor takes s.mu for op on database and starts timing the hold.
func (s *Store) lockFor(op, database string) storeLockHold {
	s.mu.Lock()
	return storeLockHold{s: s, op: op, database: database, at: time.Now()}
}

// heldMS is how long the lock has been held so far, for a receipt written
// while it is still held.
func (h storeLockHold) heldMS() int64 { return time.Since(h.at).Milliseconds() }

// unlock releases s.mu and reports the hold to the watch.
func (h storeLockHold) unlock() time.Duration {
	held := time.Since(h.at)
	h.s.mu.Unlock()
	h.s.lockWatch.observe(h.s.log, h.op, h.database, held)
	return held
}

func (w *storeLockWatch) observe(log *slog.Logger, op, database string, held time.Duration) {
	now := time.Now()
	w.mu.Lock()
	if held <= storeLockSlowHold {
		holds, age, longest, longestOp, longestDB, warned := w.holds, now.Sub(w.started), w.longest, w.longestOp, w.longestDB, w.warned
		w.holds, w.started, w.longest, w.longestOp, w.longestDB, w.warned = 0, time.Time{}, 0, "", "", false
		w.mu.Unlock()
		if holds > 0 && warned && log != nil {
			log.Info("palace store lock streak ended", "module", "palace", "operation", "store_lock", "ended_by", op,
				"database", database, "hold_ms", held.Milliseconds(), "streak_holds", holds, "streak_ms", age.Milliseconds(),
				"longest_hold_ms", longest.Milliseconds(), "longest_operation", longestOp, "longest_database", longestDB)
		}
		return
	}
	if w.holds == 0 {
		w.started = now.Add(-held)
	}
	w.holds++
	if held > w.longest {
		w.longest, w.longestOp, w.longestDB = held, op, database
	}
	warn := !w.warned && (w.holds >= storeLockStreakHolds || now.Sub(w.started) >= storeLockStreakAge)
	if warn {
		w.warned = true
	}
	holds, age, longest, longestOp, longestDB := w.holds, now.Sub(w.started), w.longest, w.longestOp, w.longestDB
	w.mu.Unlock()
	if log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "store_lock", "held_by", op, "database", database,
		"hold_ms", held.Milliseconds(), "streak_holds", holds, "streak_ms", age.Milliseconds(),
		"longest_hold_ms", longest.Milliseconds(), "longest_operation", longestOp, "longest_database", longestDB}
	if warn {
		log.Warn("palace store lock held over 2 s repeatedly; every Palace caller waits behind it",
			append(args, "effect", "saves, recalls and whiffs queue on this lock until the streak ends")...)
		return
	}
	log.Debug("palace store lock held over 2 s", args...)
}
