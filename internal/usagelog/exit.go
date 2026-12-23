package usagelog

import (
	"errors"
	"fmt"
	"time"
)

// ErrStillWriting: a usage write had not ended when the time ran out. It can
// still reach its month file, so the profile must not go to another process.
var ErrStillWriting = errors.New("a usage write is still running")

// ErrClosed: the last write at shutdown is done, and the profile may already
// belong to another process.
var ErrClosed = errors.New("the usage log is closed for shutdown")

// ExitCount is what the last write of the held lines came to. Unconfirmed
// lines may or may not be in their month file: a write reported an error after
// it reached the file, or was still running when the time ran out.
type ExitCount struct{ Written, Lost, Unconfirmed int }

// WriteHeldAtExit gives every held line one last write before the process ends,
// within bound for all of them together. Each line that still cannot be written
// is one ERROR with its identity, how long it was held and the cause. It then
// closes the log: a writer that comes later is refused with ErrClosed.
//
// The error is ErrStillWriting: one of these writes, or another one that had
// the log all along (then the held lines could not even be read), was still
// running when bound ran out. No other write starts before that one ends. The
// log is not closed then, because the profile stays with this process.
func (l *Log) WriteHeldAtExit(bound time.Duration) (ExitCount, error) {
	var count ExitCount
	deadline := time.Now().Add(bound)
	for !l.mu.TryLock() {
		if time.Now().After(deadline) {
			return count, fmt.Errorf("another writer had the usage log for %s: %w", bound, ErrStillWriting)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var running <-chan writeResult // the write that did not end in time
	defer func() {
		l.held = nil
		if running == nil {
			l.closed = true
			l.mu.Unlock()
			return
		}
		go func() { <-running; l.mu.Unlock() }() // the log stays taken until that write ends
	}()
	for _, held := range l.held {
		uncertain, stuck, err := l.writeHeldBy(deadline, held)
		if stuck != nil {
			running = stuck
		}
		if err == nil {
			count.Written++
			continue
		}
		decision, effect := "lost", "this usage line is lost from history; its tokens and cost are not counted"
		if uncertain {
			count.Unconfirmed++
			decision, effect = "uncertain", "this usage line may or may not be in history"
		} else {
			count.Lost++
		}
		fields := []any{"module", "usage", "path", Path(held.line.At), "kind", held.line.Kind, "decision", decision}
		fields = append(fields, held.line.identity().fields()...)
		l.log.Error("usage: held line not written at exit", append(fields,
			"held_ms", time.Since(held.at).Milliseconds(), "effect", effect, "cause", err.Error())...)
	}
	if running != nil {
		return count, fmt.Errorf("the last write of a held line did not end within %s: %w", bound, ErrStillWriting)
	}
	return count, nil
}

// refuseClosed reports a line that came after the log was closed.
func (l *Log) refuseClosed(line Line) error {
	fields := []any{"module", "usage", "path", Path(line.At), "kind", line.Kind, "decision", "refused"}
	l.log.Error("usage: line refused after the log was closed", append(append(fields, line.identity().fields()...),
		"effect", "this usage line is lost from history; its tokens and cost are not counted", "cause", ErrClosed.Error())...)
	return ErrClosed
}

type writeResult struct {
	uncertain bool
	err       error
}

// writeHeldBy is writeHeld that stops waiting at deadline. The file calls take
// no deadline of their own, so one that is stuck is left behind and returned as
// running, which receives when it ends.
func (l *Log) writeHeldBy(deadline time.Time, held heldLine) (uncertain bool, running <-chan writeResult, err error) {
	left := time.Until(deadline)
	if left <= 0 {
		return held.uncertain, nil, errors.New("the time for the last write ran out before this line's turn; it was held because: " + held.cause)
	}
	done := make(chan writeResult, 1)
	go func() {
		uncertain, err := l.writeHeld(held)
		done <- writeResult{uncertain, err}
	}()
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.uncertain, nil, r.err
	case <-timer.C:
		return true, done, errors.New("the last write was still running when its time ran out; it was held because: " + held.cause)
	}
}
