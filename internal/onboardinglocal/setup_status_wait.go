package onboardinglocal

import (
	"context"
	"time"
)

// A status write already in flight is a local job-file replacement. A second
// writer for the same operation waits this long for it before giving up.
const setupStatusWriteWait = 4 * time.Second

// lockSetupStatusWriter takes the setup writer gate for op's next status
// write. A concurrent change (a cancellation, a process exit, a cleanup
// observation) waits for a write that is already in flight and is then saved
// after it, never dropped. A retained write whose outcome is unconfirmed still
// refuses later writes until it is confirmed. On success m.setupMu is held.
func (m *Manager) lockSetupStatusWriter(ctx context.Context, op *operation) error {
	started := time.Now()
	waited := false
	for {
		m.setupMu.Lock()
		if err := ctx.Err(); err != nil {
			m.setupMu.Unlock()
			return err
		}
		m.mu.Lock()
		earlier := op.setupStatusAttempt
		if earlier == nil {
			m.mu.Unlock()
			if waited {
				m.log.Debug("onboarding setup status write waited for an earlier write", "module", "onboarding.local", "operation_id", op.id, "waited_ms", time.Since(started).Milliseconds())
			}
			return nil
		}
		inFlight, attempted := earlier.inFlight, earlier.attempted
		var settled <-chan struct{}
		if inFlight {
			settled = setupStatusSettledLocked(op)
		}
		m.mu.Unlock()
		m.setupMu.Unlock()
		if !inFlight {
			m.log.Warn("onboarding setup status write refused behind an unconfirmed earlier write", "module", "onboarding.local", "operation_id", op.id, "earlier_attempted", attempted, "cause_type", "persistence_unconfirmed")
			return &Error{Cause: "persistence_unconfirmed", Message: "The previous setup status write remains unconfirmed."}
		}
		waited = true
		remaining := setupStatusWriteWait - time.Since(started)
		if remaining <= 0 {
			return m.setupStatusWaitExpired(op, started)
		}
		timer := time.NewTimer(remaining)
		select {
		case <-settled:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			m.log.Info("onboarding setup status write stopped waiting for an earlier write", "module", "onboarding.local", "operation_id", op.id, "waited_ms", time.Since(started).Milliseconds(), "cause_type", "caller_cancelled")
			return ctx.Err()
		case <-timer.C:
			return m.setupStatusWaitExpired(op, started)
		}
	}
}

func (m *Manager) setupStatusWaitExpired(op *operation, started time.Time) error {
	m.log.Warn("onboarding setup status write gave up waiting for an earlier write that did not settle", "module", "onboarding.local", "operation_id", op.id, "waited_ms", time.Since(started).Milliseconds(), "cause_type", "persistence_unconfirmed")
	return &Error{Cause: "persistence_unconfirmed", Message: "The previous setup status write remains unconfirmed."}
}

// setupStatusSettledLocked returns a channel closed the next time any of op's
// status writes settles. m.mu must be held. A waiter re-reads the attempt
// after waking, so an early wake only repeats its check.
func setupStatusSettledLocked(op *operation) <-chan struct{} {
	if op.setupStatusSettled == nil {
		op.setupStatusSettled = make(chan struct{})
	}
	return op.setupStatusSettled
}

// wakeSetupStatusWritersLocked is called wherever a status attempt stops
// being in flight or is cleared. m.mu must be held.
func wakeSetupStatusWritersLocked(op *operation) {
	if op.setupStatusSettled != nil {
		close(op.setupStatusSettled)
		op.setupStatusSettled = nil
	}
}
