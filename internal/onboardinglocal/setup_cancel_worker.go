package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cancellation may wait on Jobs, filesystem writes, or process cleanup. Keep
// exactly one owned worker until it actually exits; an expired response is not
// evidence that the cancellation did or did not take effect.
const setupCancelResponseWait = 4 * time.Second

func (m *Manager) CancelSetupForPrincipal(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	if ctx == nil || invalidToken(string(principal), 128) || invalidToken(operationID, 128) {
		return seam.LocalModelSnapshot{}, unavailableSetupJob()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	m.mu.Lock()
	if m.closed || m.setupCancelWorker {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "A setup cancellation is still being checked. Check the original operation."}
	}
	m.setupCancelWorker = true
	m.wg.Add(1)
	m.mu.Unlock()

	workerCtx, cancel := context.WithTimeout(ctx, setupCancelResponseWait)
	defer cancel()
	result := make(chan setupAdmissionResult, 1)
	go func() {
		defer m.wg.Done()
		defer func() {
			if recover() != nil {
				m.log.Error("onboarding setup cancellation outcome is unconfirmed after worker panic", "module", "onboarding.local", "operation_id", operationID, "cause_type", "cancellation_unconfirmed")
				result <- setupAdmissionResult{err: setupCancelUnconfirmed()}
			}
			m.mu.Lock()
			m.setupCancelWorker = false
			m.mu.Unlock()
		}()
		snapshot, err := m.cancelSetupForPrincipalOwned(workerCtx, principal, operationID)
		result <- setupAdmissionResult{snapshot: snapshot, err: err}
	}()
	select {
	case reply := <-result:
		return reply.snapshot, reply.err
	case <-workerCtx.Done():
		return seam.LocalModelSnapshot{}, setupCancelUnconfirmed()
	}
}

func setupCancelUnconfirmed() error {
	return &Error{Cause: "cancellation_unconfirmed", Message: "Cancellation is unconfirmed. Check the original operation for its current outcome."}
}
