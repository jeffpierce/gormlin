package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Setup admission includes synchronous filesystem operations. A single owned
// worker bounds their resource use even when the filesystem cannot return.
const setupAdmissionResponseWait = 4 * time.Second

type setupAdmissionResult struct {
	snapshot seam.LocalModelSnapshot
	err      error
}

func (m *Manager) StartEmbeddingSetupForPrincipal(ctx context.Context, principal seam.OpaqueID, commandID string, consent seam.LocalModelSetupConsent) (seam.LocalModelSnapshot, error) {
	if ctx == nil {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Setup requires a request context."}
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	m.mu.Lock()
	if m.closed || m.setupStartWorker {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup admission is still being checked; check the original operation."}
	}
	m.setupStartWorker = true
	m.wg.Add(1)
	m.mu.Unlock()

	workerCtx, cancel := context.WithTimeout(ctx, setupAdmissionResponseWait)
	defer cancel()
	result := make(chan setupAdmissionResult, 1)
	go func() {
		defer m.wg.Done()
		// Deferred calls run last-registered first: the panic check, then
		// the notification and the release of the worker reservation, and
		// only then the answer. A caller that has its answer can start the
		// next admission at once; it is never told this one is still being
		// checked.
		reply := setupAdmissionResult{err: setupAdmissionUnconfirmed()}
		defer func() { result <- reply }()
		defer func() {
			// Keep the worker reservation while delivering this notification;
			// a stalled callback must not permit unbounded successor workers.
			func() {
				defer func() {
					if recover() != nil {
						m.log.Error("onboarding setup admission notification failed", "module", "onboarding.local", "operation_id", commandID)
					}
				}()
				m.changedGlobal()
			}()
			m.mu.Lock()
			m.setupStartWorker = false
			m.bumpSetupProjection()
			m.mu.Unlock()
		}()
		defer func() {
			if recover() != nil {
				m.log.Error("onboarding setup admission outcome is unconfirmed after worker panic", "module", "onboarding.local", "operation_id", commandID, "cause_type", "persistence_unconfirmed")
				reply = setupAdmissionResult{err: setupAdmissionUnconfirmed()}
			}
		}()
		snapshot, err := m.startEmbeddingSetupForPrincipalOwned(workerCtx, principal, commandID, consent)
		reply = setupAdmissionResult{snapshot: snapshot, err: err}
	}()
	select {
	case reply := <-result:
		return reply.snapshot, reply.err
	case <-workerCtx.Done():
		return seam.LocalModelSnapshot{}, setupAdmissionUnconfirmed()
	}
}

func setupAdmissionUnconfirmed() error {
	return &Error{Cause: "persistence_unconfirmed", Message: "Setup admission could not be confirmed. Check the original operation before another action."}
}
