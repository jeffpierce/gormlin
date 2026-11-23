package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// publishSetupAdmission holds the projection and pin guards only for the
// in-memory publication. Both guards are released even if publication panics.
func (m *Manager) publishSetupAdmission(ctx context.Context, op *operation, slot *setupPinRelease, write *setupPinnedAttempt, live uint64, workerReserved *bool) (seam.LocalModelOperation, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.setupProjectionVersion()
	if m.closed || ctx.Err() != nil || !ok {
		return seam.LocalModelOperation{}, false
	}
	// TryCommit reports busy while any job write holds the store lock: a moment, not
	// a refusal. Wait it out (bounded) instead of failing the setup start (L2 FOUND).
	guard, err := commitPinWaiting(ctx, write.pin)
	if err != nil {
		return seam.LocalModelOperation{}, false
	}
	defer guard()
	m.wg.Add(1)
	*workerReserved = true
	m.seq++
	op.seq = m.seq
	slot.owner = nil
	m.ops[op.setupJobID] = op
	m.bumpSetupProjection()
	return op.view, true
}
