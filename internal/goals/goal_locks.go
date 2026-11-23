package goals

import (
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The goal store's locks, from widest to narrowest. None is held while waiting for another of the same
// level, and a holder only ever takes the ones on its right (never back to the left), so they cannot
// deadlock:
//
//	operation lock -> cross-goal lock (create | link | acceptance) -> goal lock -> opMemory / mem
//
//   - goal lock (lockGoal): one per goal id. It serializes the writers of that goal's file (load, change,
//     save) and nothing else. A slow write of goal A never delays goal B, a pause or stop of B, or a read.
//   - operation lock (lockOperation): one per operation. CaptureGoalExecution holds it so one operation
//     is selected once.
//   - create / link / acceptance locks: the few decisions that look across goals (one live goal per
//     conversation, which goal owns a child work origin or a usage attempt, an acceptance command id used
//     once). They serialize only those decisions with each other; no pause, stop, resume or read takes them.
//   - opMemory has its own lock for its maps and mem guards two counters. Both are held only for map and
//     counter operations, never across file I/O or a call outside the package.
//
// Readers (list, current view, read by id, history) take no lock: jobfiles replaces a goal's file whole
// and serializes that replacement against its own reads, so a read sees the goal before or after a write,
// never half of it.

const (
	// slowLockWait and slowLockHold are when a goal lock's wait or hold is worth a line in the log.
	slowLockWait = 250 * time.Millisecond
	slowLockHold = 500 * time.Millisecond
)

// goalLocks is the map of per-key mutexes. Its own mutex guards the map and the holder labels only.
type goalLocks struct {
	mu    sync.Mutex
	byKey map[string]*keyedLock
}

type keyedLock struct {
	mu     sync.Mutex
	refs   int    // holders and waiters; the entry is dropped when it reaches zero
	holder string // site of the current holder, named in the line a slow wait logs
}

func (l *goalLocks) acquireRef(key string) *keyedLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byKey == nil {
		l.byKey = map[string]*keyedLock{}
	}
	k := l.byKey[key]
	if k == nil {
		k = &keyedLock{}
		l.byKey[key] = k
	}
	k.refs++
	return k
}

func (l *goalLocks) holderOf(k *keyedLock) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return k.holder
}

func (l *goalLocks) setHolder(k *keyedLock, site string) {
	l.mu.Lock()
	k.holder = site
	l.mu.Unlock()
}

func (l *goalLocks) dropRef(key string, k *keyedLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k.holder = ""
	if k.refs--; k.refs == 0 {
		delete(l.byKey, key)
	}
}

// lockKeyed takes the lock for key and returns how long it waited and the function that releases it. The
// release is where a slow wait or hold is logged, after the lock is free.
func (s *Store) lockKeyed(key, site string, attrs func() []any) (unlock func(), wait time.Duration) {
	asked := time.Now()
	k := s.locks.acquireRef(key)
	blockedBy := ""
	if !k.mu.TryLock() {
		blockedBy = s.locks.holderOf(k)
		k.mu.Lock()
	}
	acquired := time.Now()
	s.locks.setHolder(k, site)
	wait = acquired.Sub(asked)
	return func() {
		hold := time.Since(acquired)
		k.mu.Unlock()
		s.locks.dropRef(key, k)
		if wait >= slowLockWait || hold >= slowLockHold {
			s.noteSlowLock(attrs(), site, blockedBy, wait, hold)
		}
	}, wait
}

// lockGoal takes goal id's lock for site (the operation's name, for the log).
func (s *Store) lockGoal(id seam.OpaqueID, site string) func() {
	unlock, _ := s.lockGoalTimed(id, site)
	return unlock
}

// lockGoalTimed is lockGoal for a caller that also reports how long it waited.
func (s *Store) lockGoalTimed(id seam.OpaqueID, site string) (func(), time.Duration) {
	return s.lockKeyed("goal:"+string(id), site, func() []any { return []any{"goal_id", id} })
}

// lockOperation takes the lock that makes one operation's goal selection happen once.
func (s *Store) lockOperation(id seam.OpaqueID, site string) func() {
	unlock, _ := s.lockKeyed("op:"+string(id), site, func() []any { return []any{"operation_id", id} })
	return unlock
}

// noteSlowLock logs a lock that was waited for or held for long, once it is released. blocked_by is the
// site that held the lock when this caller arrived, empty when the lock was free.
func (s *Store) noteSlowLock(who []any, site, blockedBy string, wait, hold time.Duration) {
	if s == nil || s.log == nil {
		return
	}
	attrs := append([]any{"module", "goals"}, who...)
	attrs = append(attrs, "site", site, "wait_ms", wait.Milliseconds(), "hold_ms", hold.Milliseconds(), "blocked_by", blockedBy,
		"effect", "only other writers of this goal waited; no other goal, no read and no pause, stop or resume of another goal")
	s.log.Info("goal store lock slow", attrs...)
}

// crossGoal holds the three locks for decisions that span goals (see the table at the top of this file).
type crossGoal struct {
	create sync.Mutex // goal creation: one live goal per conversation, one goal per plan origin
	link   sync.Mutex // which goal owns a child work origin; which goal a usage attempt belongs to
	accept sync.Mutex // an efficiency acceptance command id is recorded once across every retained goal
}
