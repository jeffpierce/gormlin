package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each cold route retains at most one worker until its synchronous storage
// and resource operation actually exits, even when its caller stops waiting.
const setupColdResponseWait = 4 * time.Second

type setupColdWorkerResult struct {
	row seam.LocalModelSetupJob
	err error
}

func (m *Manager) runSetupColdWorker(ctx context.Context, recovery bool, run func(context.Context) (seam.LocalModelSetupJob, error)) (seam.LocalModelSetupJob, error) {
	if ctx == nil {
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	m.mu.Lock()
	busy := m.setupAcknowledgeWorker
	if recovery {
		busy = m.setupProcessRecoveryWorker
	}
	if m.closed || busy {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "A setup operation is still being checked. Refresh its original result."}
	}
	if recovery {
		m.setupProcessRecoveryWorker = true
	} else {
		m.setupAcknowledgeWorker = true
	}
	m.wg.Add(1)
	m.mu.Unlock()

	workerCtx, cancel := context.WithTimeout(ctx, setupColdResponseWait)
	defer cancel()
	result := make(chan setupColdWorkerResult, 1)
	go func() {
		defer m.wg.Done()
		var reply setupColdWorkerResult
		defer func() {
			if recover() != nil {
				reply.err = setupColdWorkerUnconfirmed(recovery)
				func() {
					defer func() { _ = recover() }()
					m.log.Error("onboarding setup cold operation outcome is unconfirmed after panic", "module", "onboarding.local", "cause_type", "persistence_unconfirmed")
				}()
			}
			m.mu.Lock()
			if recovery {
				m.setupProcessRecoveryWorker = false
			} else {
				m.setupAcknowledgeWorker = false
			}
			m.mu.Unlock()
			result <- reply
		}()
		reply.row, reply.err = run(workerCtx)
	}()
	select {
	case reply := <-result:
		return reply.row, reply.err
	case <-workerCtx.Done():
		return seam.LocalModelSetupJob{}, setupColdWorkerUnconfirmed(recovery)
	}
}

func setupColdWorkerUnconfirmed(recovery bool) error {
	if recovery {
		return &Error{Cause: "recovery_unconfirmed", Message: "Process recovery is unconfirmed. Refresh the original setup job before taking another action."}
	}
	return &Error{Cause: "persistence_unconfirmed", Message: "The setup review is unconfirmed. Refresh the original setup job before taking another action."}
}

func (m *Manager) AcknowledgeSetupJob(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string) (seam.LocalModelSetupJob, error) {
	return m.runSetupColdWorker(ctx, false, func(workerCtx context.Context) (seam.LocalModelSetupJob, error) {
		return m.acknowledgeSetupJobOwned(workerCtx, principal, jobID, expectedVersion)
	})
}

func (m *Manager) RecoverSetupProcess(ctx context.Context, principal seam.OpaqueID, jobID, resourceID, expectedVersion, commandID string) (seam.LocalModelSetupJob, error) {
	return m.runSetupColdWorker(ctx, true, func(workerCtx context.Context) (seam.LocalModelSetupJob, error) {
		return m.recoverSetupProcessOwned(workerCtx, principal, jobID, resourceID, expectedVersion, commandID)
	})
}
