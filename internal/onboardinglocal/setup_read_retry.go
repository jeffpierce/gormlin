package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Setup reads are optimistic: a read that overlaps a jobs write or a setup
// state change is refused rather than mixing two states. While a setup runs
// it saves its status every few seconds, so a refusal caused by such a change
// is retried after this host's own in-flight setup writes settle. A refusal
// on a state that did not move is a real answer and is returned at once.
const setupReadAttempts = 8

type setupReadMark struct {
	epoch uint64
	stamp jobfiles.RetainedStamp
}

func (m *Manager) currentSetupReadMark() setupReadMark {
	epoch, _ := m.setupProjectionVersion()
	mark := setupReadMark{epoch: epoch}
	if store, err := m.readSetupJobStore(); err == nil {
		mark.stamp = store.RetainedStamp()
	}
	return mark
}

func retryChangedSetupRead[T any](m *Manager, ctx context.Context, kind string, unconfirmed func(T) bool, read func(context.Context) (T, error)) (T, error) {
	var value T
	var err error
	for attempt := 1; ; attempt++ {
		if waitErr := m.waitOwnSetupWrites(ctx, kind); waitErr != nil {
			return value, waitErr
		}
		before := m.currentSetupReadMark()
		value, err = read(ctx)
		refused := typedCause(err, "") == "setup_storage_unavailable" || (err == nil && unconfirmed(value))
		if !refused || ctx.Err() != nil {
			if attempt > 1 {
				m.log.Debug("onboarding setup read settled after concurrent setup changes", "module", "onboarding.local", "read", kind, "attempts", attempt, "ok", err == nil)
			}
			return value, err
		}
		if m.currentSetupReadMark() == before {
			return value, err
		}
		if attempt == setupReadAttempts {
			m.log.Warn("onboarding setup read kept overlapping setup changes", "module", "onboarding.local", "read", kind, "attempts", attempt, "cause_type", "setup_storage_unavailable")
			return value, err
		}
	}
}

// waitOwnSetupWrites returns once no setup status write of this host is in
// flight, so the next read attempt does not start inside a write.
func (m *Manager) waitOwnSetupWrites(ctx context.Context, kind string) error {
	for {
		m.mu.Lock()
		var settled <-chan struct{}
		operationID := ""
		for _, op := range m.ops {
			if op != nil && op.setupStatusAttempt != nil && op.setupStatusAttempt.inFlight {
				settled, operationID = setupStatusSettledLocked(op), op.id
				break
			}
		}
		m.mu.Unlock()
		if settled == nil {
			return nil
		}
		select {
		case <-settled:
		case <-ctx.Done():
			m.log.Info("onboarding setup read stopped waiting for a setup status write", "module", "onboarding.local", "read", kind, "operation_id", operationID, "cause_type", "caller_cancelled")
			return ctx.Err()
		}
	}
}
