package palace

// store_lock_watch.go — how long the Store lock is held, measured where the
// big holders take it (gormlin_bugs:580; levels per jeff:215). One hold over
// 2 s is DEBUG. Holds over 2 s with less than 30 s between them are a streak:
// short holds in between do not end it, because real work always has some (a
// whiff, a read) between its slow steps. The streak's 3rd slow hold, or its
// first slow hold once it has lasted 30 s, is one WARN naming the operation
// and the database (this is about to break: every Palace caller queues behind
// it). The first hold of any length that comes 30 s after the streak's last
// slow hold ends it with one INFO. A streak that never reached its WARN ends
// silently.

import (
	"log/slog"
	"sync"
	"time"
)

const (
	storeLockSlowHold    = 2 * time.Second
	storeLockStreakHolds = 3
	storeLockStreakAge   = 30 * time.Second
	storeLockStreakQuiet = 30 * time.Second
)

type storeLockWatch struct {
	mu                   sync.Mutex
	holds                int
	started, lastSlow    time.Time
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
	w.observeAt(log, op, database, held, time.Now())
}

// observeAt is observe with the clock passed in, so a test can replay a
// workload's holds over minutes without waiting for them.
func (w *storeLockWatch) observeAt(log *slog.Logger, op, database string, held time.Duration, now time.Time) {
	w.mu.Lock()
	var ended []any
	if w.holds > 0 && now.Sub(w.lastSlow) >= storeLockStreakQuiet {
		if w.warned {
			ended = []any{"module", "palace", "operation", "store_lock", "ended_by", op, "database", database,
				"hold_ms", held.Milliseconds(), "streak_holds", w.holds, "streak_ms", w.lastSlow.Sub(w.started).Milliseconds(),
				"quiet_ms", now.Sub(w.lastSlow).Milliseconds(), "longest_hold_ms", w.longest.Milliseconds(),
				"longest_operation", w.longestOp, "longest_database", w.longestDB}
		}
		w.holds, w.started, w.lastSlow, w.longest, w.longestOp, w.longestDB, w.warned = 0, time.Time{}, time.Time{}, 0, "", "", false
	}
	if held <= storeLockSlowHold {
		w.mu.Unlock()
		if ended != nil && log != nil {
			log.Info("palace store lock streak ended", ended...)
		}
		return
	}
	if w.holds == 0 {
		w.started = now.Add(-held)
	}
	w.holds++
	w.lastSlow = now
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
	if ended != nil {
		log.Info("palace store lock streak ended", ended...)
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
