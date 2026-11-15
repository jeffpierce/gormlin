package onboardinglocal

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// reserveSetupAux allocates a Jobs-owned slot before entering the owner lock.
func reserveSetupAux(store *jobfiles.Store) (*jobfiles.FinalizationRelease, error) {
	slot, err := store.TryReserveFinalizationHandoff()
	if err != nil {
		return nil, err
	}
	return slot, nil
}

// publishSetupAuxLocked runs under m.mu. An already-owned operation may save
// owed cleanup after shutdown, but new cold actions cannot start then.
func (m *Manager) publishSetupAuxLocked(slot *jobfiles.FinalizationRelease, op *operation) bool {
	if m.setupAuxHandoffs == nil {
		m.setupAuxHandoffs = make(map[*jobfiles.FinalizationRelease]struct{})
	}
	m.setupAuxHandoffs[slot] = struct{}{}
	if m.closed && (op == nil || m.ops[op.setupJobID] != op || op.setupLease == nil ||
		op.setupLease.releasing || op.setupLease.handedOff || op.setupStatusPreparations == 0) {
		return false
	}
	return true
}

// finishSetupAux publishes last-use and transfer before dropping the local
// registry entry. Jobs retains and drains the exact bound resource thereafter.
func (m *Manager) finishSetupAux(slot *jobfiles.FinalizationRelease) {
	if slot == nil {
		return
	}
	if slot.FinishHandoff() != nil || slot.Transfer() != nil {
		return
	}
	m.mu.Lock()
	delete(m.setupAuxHandoffs, slot)
	m.mu.Unlock()
}

func (m *Manager) beginSetupAuxPin(ctx context.Context, store *jobfiles.Store, id string, op *operation) (*setupPinnedAttempt, error) {
	if ctx == nil || store == nil {
		return nil, errors.New("setup write authority is unavailable")
	}
	deadline := time.NewTimer(50 * time.Millisecond)
	defer deadline.Stop()
	started := time.Now()
	for tries := 0; tries < 32; tries++ {
		attempt, err := m.tryBeginSetupAuxPin(ctx, store, id, op)
		if err == nil || !errors.Is(err, jobfiles.ErrFinalizationBusy) {
			if tries != 0 {
				m.logSetupPinRetry(op, tries, started, err == nil)
			}
			return attempt, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		closed := m.closed
		owed := op != nil && m.ops[op.setupJobID] == op && op.setupLease != nil && !op.setupLease.releasing && !op.setupLease.handedOff && op.setupStatusPreparations != 0
		m.mu.Unlock()
		if closed && !owed {
			return nil, errSetupShutdownHandoff
		}
		// Only already-transferred releases are eligible; this is nonblocking
		// and occurs before any candidate or writer is entered.
		_ = store.TryDrainFinalizationReleases()
		pause := time.NewTimer(2 * time.Millisecond)
		select {
		case <-ctx.Done():
			pause.Stop()
			return nil, ctx.Err()
		case <-deadline.C:
			pause.Stop()
			m.logSetupPinRetry(op, tries+1, started, false)
			return nil, err
		case <-pause.C:
		}
	}
	m.logSetupPinRetry(op, 32, started, false)
	return nil, jobfiles.ErrFinalizationBusy
}

func (m *Manager) logSetupPinRetry(op *operation, tries int, started time.Time, acquired bool) {
	defer func() { _ = recover() }()
	m.log.Debug("onboarding setup status pin acquisition retried", "module", "onboarding.local", "operation_id", operationID(op), "cause_type", "finalization_busy", "attempts", tries, "wait_ms", time.Since(started).Milliseconds(), "acquired", acquired)
}

func (m *Manager) tryBeginSetupAuxPin(ctx context.Context, store *jobfiles.Store, id string, op *operation) (*setupPinnedAttempt, error) {
	slot, err := reserveSetupAux(store)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if !m.publishSetupAuxLocked(slot, op) {
		m.mu.Unlock()
		m.finishSetupAux(slot)
		return nil, errSetupShutdownHandoff
	}
	// The Jobs acquire only uses try-locks and does no I/O. Holding m.mu
	// makes the Close snapshot see either no slot or its already-bound pin.
	attempt, err := beginSetupAdmissionPinnedAttempt(ctx, store, id, slot)
	if m.closed {
		_ = slot.Transfer()
	}
	m.mu.Unlock()
	if err != nil {
		m.finishSetupAux(slot)
		return nil, err
	}
	return attempt, nil
}

func (m *Manager) beginSetupAuxOwner(ctx context.Context, store *jobfiles.Store, id string) (*jobfiles.FinalizationRelease, error) {
	slot, err := reserveSetupAux(store)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if !m.publishSetupAuxLocked(slot, nil) {
		m.mu.Unlock()
		m.finishSetupAux(slot)
		return nil, errSetupShutdownHandoff
	}
	_, transferred, err := slot.TryAcquireOwner(ctx, id)
	m.mu.Unlock()
	if err != nil || transferred {
		m.finishSetupAux(slot)
		if err != nil {
			return nil, err
		}
		return nil, errSetupShutdownHandoff
	}
	return slot, nil
}

func (m *Manager) finishSetupAuxPin(attempt *setupPinnedAttempt) {
	if attempt != nil {
		if attempt.release == nil {
			// Legacy in-memory attempts predate reserved handoff ownership.
			attempt.close()
			return
		}
		m.finishSetupAux(attempt.release)
	}
}
