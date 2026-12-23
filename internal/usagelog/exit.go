package usagelog

import (
	"errors"
	"fmt"
	"time"
)

// ExitCount is what the last write of the held lines came to. Unconfirmed
// lines may or may not be in their month file: a write reported an error after
// it reached the file, or was still running when the time ran out.
type ExitCount struct{ Written, Lost, Unconfirmed int }

// WriteHeldAtExit gives every held line one last write before the process ends,
// within bound for all of them together. Each line that still cannot be written
// is one ERROR with its identity, how long it was held and the cause. Call it
// after the last writer has stopped: a line held later than this is lost. The
// error means another write still had the log when bound ran out, so the held
// lines could not even be read.
func (l *Log) WriteHeldAtExit(bound time.Duration) (ExitCount, error) {
	var count ExitCount
	deadline := time.Now().Add(bound)
	for !l.mu.TryLock() {
		if time.Now().After(deadline) {
			return count, fmt.Errorf("another usage write was still running after %s", bound)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer l.mu.Unlock()
	for _, held := range l.held {
		uncertain, err := l.writeHeldBy(deadline, held)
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
	l.held = nil
	return count, nil
}

// writeHeldBy is writeHeld that stops waiting at deadline. The file calls take
// no deadline of their own, so one that is stuck is left behind: the process is
// ending.
func (l *Log) writeHeldBy(deadline time.Time, held heldLine) (uncertain bool, err error) {
	left := time.Until(deadline)
	if left <= 0 {
		return held.uncertain, errors.New("the time for the last write ran out before this line's turn; it was held because: " + held.cause)
	}
	type result struct {
		uncertain bool
		err       error
	}
	done := make(chan result, 1)
	go func() {
		uncertain, err := l.writeHeld(held)
		done <- result{uncertain, err}
	}()
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.uncertain, r.err
	case <-timer.C:
		return true, errors.New("the last write was still running when its time ran out; it was held because: " + held.cause)
	}
}
