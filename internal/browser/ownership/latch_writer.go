package ownership

import (
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errLatchStale = errors.New("browser ownership: latch intent superseded")
var errLatchPersistenceFailed = errors.New("browser ownership: durable auto-acquire switch write failed")

// IsLatchPersistenceFailure identifies a safe-to-summarize settings failure
// without exposing the underlying filesystem error to the Browser surface.
func IsLatchPersistenceFailure(err error) bool { return errors.Is(err, errLatchPersistenceFailed) }

type latchIntent struct {
	revision uint64
	stateRev uint64
	auto     bool
	after    time.Time
	cause    string
	recovery bool
}

func (a *Authority) stageLatch(revision uint64, auto bool, after time.Time, cause string) (latchIntent, error) {
	a.mu.Lock()
	if a.state.Revision != revision || a.state.AutoAcquire != auto {
		a.mu.Unlock()
		return latchIntent{}, revoked()
	}
	intent := a.newLatchLocked(revision, auto, after, cause, false)
	a.mu.Unlock()
	a.notify()
	return *intent, nil
}

func (a *Authority) newLatchLocked(revision uint64, auto bool, after time.Time, cause string, recovery bool) *latchIntent {
	a.latchRevision++
	a.latchStatusRevision++
	intent := &latchIntent{revision: a.latchRevision, stateRev: revision, auto: auto, after: after, cause: cause, recovery: recovery}
	a.latchIntent = intent
	// A newer intent supersedes the failure recorded for the old one.
	a.latchFailure = ""
	return intent
}

func (a *Authority) persistLatch(revision uint64, auto bool, after time.Time, cause string) error {
	intent, err := a.stageLatch(revision, auto, after, cause)
	if err != nil {
		return err
	}
	err = a.commitLatch(intent, false)
	if err != nil && !errors.Is(err, errLatchStale) {
		a.wakeLatchWriter()
	}
	return err
}

func (a *Authority) commitLatch(intent latchIntent, final bool) error {
	a.commitMu.Lock()
	defer a.commitMu.Unlock()
	return a.commitLatchUnderFence(intent, final)
}

// Validation and the settings write share commitMu. The general state mutex is
// released before touching settings.json, so Take Wheel and Stop can revoke.
func (a *Authority) commitLatchUnderFence(intent latchIntent, final bool) error {
	a.mu.Lock()
	if a.latchIntent == nil || a.latchIntent.revision != intent.revision {
		a.mu.Unlock()
		return errLatchStale
	}
	if a.latchCommitted == intent.revision {
		a.mu.Unlock()
		return nil
	}
	if !a.intentCurrentLocked(intent) {
		intent = *a.newLatchLocked(a.state.Revision, a.state.AutoAcquire, a.eligibleAfter, intent.cause, intent.recovery)
		a.mu.Unlock()
		a.notify()
		if !final {
			a.wakeLatchWriter()
		}
		return errLatchStale
	}
	a.mu.Unlock()

	err := a.store.WriteSwitch(intent.auto, intent.after, intent.cause)
	if err != nil {
		return a.recordLatchFailure(intent, err, final)
	}

	a.mu.Lock()
	if a.latchIntent == nil || a.latchIntent.revision != intent.revision || !a.intentCurrentLocked(intent) {
		if a.latchIntent != nil && a.latchIntent.revision == intent.revision {
			a.newLatchLocked(a.state.Revision, a.state.AutoAcquire, a.eligibleAfter, intent.cause, intent.recovery)
		}
		a.mu.Unlock()
		a.notify()
		if !final {
			a.wakeLatchWriter()
		}
		return errLatchStale
	}
	a.latchCommitted = intent.revision
	a.latchFailure = ""
	a.latchStatusRevision++
	if intent.recovery && a.state.Cause == "latch_persistence_failed" {
		a.state.Cause = "operator_revoked_grant"
	}
	a.mu.Unlock()
	a.notify()
	a.log.Info("browser ownership latch durable", "module", "browser", "target_id", a.target,
		"generation", a.generation, "latch_revision", intent.revision, "state_revision", intent.stateRev,
		"auto_acquire", intent.auto, "cause", intent.cause)
	return nil
}

func (a *Authority) intentCurrentLocked(intent latchIntent) bool {
	return a.state.Revision == intent.stateRev && a.state.AutoAcquire == intent.auto && a.eligibleAfter.Equal(intent.after)
}

func (a *Authority) recordLatchFailure(intent latchIntent, cause error, final bool) error {
	a.mu.Lock()
	current := a.latchIntent != nil && a.latchIntent.revision == intent.revision && a.intentCurrentLocked(intent)
	if !current {
		if a.latchIntent != nil && a.latchIntent.revision == intent.revision {
			a.newLatchLocked(a.state.Revision, a.state.AutoAcquire, a.eligibleAfter, intent.cause, intent.recovery)
		}
		a.mu.Unlock()
		if !final {
			a.wakeLatchWriter()
		}
		return errLatchStale
	}
	statusChanged := a.latchFailure == ""
	a.latchFailure = "settings_write_failed"
	if statusChanged && !intent.auto {
		a.latchStatusRevision++
	}
	if intent.auto {
		state := clone(a.state)
		state.Revision++
		state.AutoAcquire = false
		state.Resumable = false
		state.Cause = "latch_persistence_failed"
		a.setLocked(state)
		a.newLatchLocked(state.Revision, false, a.eligibleAfter, "latch_persistence_recovery", true)
		a.mu.Unlock()
		a.notify()
		if !final {
			a.wakeLatchWriter()
		}
	} else {
		a.mu.Unlock()
		if statusChanged {
			a.notify()
		}
	}
	a.log.Error("browser ownership latch write failed", "module", "browser", "target_id", a.target,
		"generation", a.generation, "latch_revision", intent.revision, "state_revision", intent.stateRev,
		"auto_acquire", intent.auto, "cause", "settings_write_failed", "retry", "latest_latch_intent",
		"error_type", reflect.TypeOf(cause).String())
	return errLatchPersistenceFailed
}

func (a *Authority) latestLatch() (latchIntent, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.latchIntent == nil || a.latchCommitted == a.latchIntent.revision {
		return latchIntent{}, false
	}
	return *a.latchIntent, true
}

// LatchDurability reports whether the current in-memory latch still needs a
// settings write and the last safe failure class, without exposing file data.
func (a *Authority) LatchDurability() (pending bool, failure string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	status := a.latchDurabilityLocked()
	return status == seam.BrowserLatchPending || status == seam.BrowserLatchFailed, a.latchFailure
}

func (a *Authority) retryLatestLatch(final bool) error {
	a.mu.Lock()
	if a.closing && !final {
		a.mu.Unlock()
		return errors.New("browser ownership: authority is shutting down")
	}
	if a.latchIntent == nil || a.latchCommitted == a.latchIntent.revision {
		a.mu.Unlock()
		return nil
	}
	intent := *a.latchIntent
	if !a.intentCurrentLocked(intent) {
		intent = *a.newLatchLocked(a.state.Revision, a.state.AutoAcquire, a.eligibleAfter, intent.cause, intent.recovery)
		a.mu.Unlock()
		a.notify()
		return a.commitLatch(intent, final)
	}
	a.mu.Unlock()
	return a.commitLatch(intent, final)
}

func (a *Authority) wakeLatchWriter() {
	select {
	case a.latchWake <- struct{}{}:
	default:
	}
}

func (a *Authority) runLatchWriter() {
	defer close(a.latchDone)
	backoff := 250 * time.Millisecond
	for {
		select {
		case <-a.latchStop:
			a.closeErr = a.flushLatestForClose()
			return
		case <-a.latchWake:
			err := a.retryLatestLatch(false)
			if errors.Is(err, errLatchStale) {
				continue
			}
			if err == nil {
				backoff = 250 * time.Millisecond
				continue
			}
			timer := time.NewTimer(backoff)
			select {
			case <-a.latchStop:
				timer.Stop()
				a.closeErr = a.flushLatestForClose()
				return
			case <-a.latchWake:
				timer.Stop()
				backoff = 250 * time.Millisecond
				// A wake during backoff means the current latest intent may have
				// changed. Keep a wake queued so the outer loop actually retries it.
				a.wakeLatchWriter()
			case <-timer.C:
				if backoff < 8*time.Second {
					backoff *= 2
				}
				a.wakeLatchWriter()
			}
		}
	}
}

func (a *Authority) flushLatestForClose() error {
	for {
		before, pending := a.latestLatch()
		if !pending {
			return nil
		}
		err := a.retryLatestLatch(true)
		after, stillPending := a.latestLatch()
		if stillPending && after.revision != before.revision {
			continue
		}
		return err
	}
}
