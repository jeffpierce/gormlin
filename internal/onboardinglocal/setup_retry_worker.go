package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A retry may wait on filesystem I/O or a Jobs lock. Its sole retained
// worker keeps the exact request and ownership reachable until it exits.
const setupRetryResponseWait = 4 * time.Second

type setupRetryInvocation struct {
	principal seam.OpaqueID
	jobID     string
	version   string
	inFlight  bool // guarded by Manager.mu
}

type setupRetryResult struct {
	job seam.LocalModelSetupJob
	err error
}

func (m *Manager) RetrySetupPersistence(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string) (seam.LocalModelSetupJob, error) {
	if ctx == nil || principal == "" || jobID == "" || len(expectedVersion) != 64 {
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	inv := &setupRetryInvocation{principal: principal, jobID: jobID, version: expectedVersion, inFlight: true}
	m.mu.Lock()
	if m.closed || m.setupRetryWorker != nil {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "A setup persistence retry is still being checked. Refresh its outcome."}
	}
	m.setupRetryWorker = inv
	m.bumpSetupProjection()
	m.wg.Add(1)
	m.mu.Unlock()

	workerCtx, cancel := context.WithTimeout(ctx, setupRetryResponseWait)
	defer cancel()
	results := make(chan setupRetryResult, 1)
	go func() {
		defer m.wg.Done()
		var result setupRetryResult
		defer func() {
			if recover() != nil {
				result = setupRetryResult{err: setupRetryUnconfirmed()}
				func() {
					defer func() { _ = recover() }()
					m.log.Error("onboarding setup persistence retry is unconfirmed after panic", "module", "onboarding.local", "job_id", jobID, "cause_type", "persistence_unconfirmed")
				}()
			}
			m.mu.Lock()
			inv.inFlight = false
			m.bumpSetupProjection()
			m.mu.Unlock()
			// Retain the gate until notification finishes, so a stalled sink
			// cannot accumulate successor retry goroutines.
			m.changedGlobal()
			m.mu.Lock()
			if m.setupRetryWorker == inv {
				m.setupRetryWorker = nil
			}
			m.mu.Unlock()
			results <- result
		}()
		m.changedGlobal()
		result.job, result.err = m.retrySetupPersistenceOwned(workerCtx, principal, jobID, expectedVersion)
	}()
	select {
	case result := <-results:
		return result.job, result.err
	case <-workerCtx.Done():
		return seam.LocalModelSetupJob{}, setupRetryUnconfirmed()
	}
}

func setupRetryUnconfirmed() error {
	return &Error{Cause: "persistence_unconfirmed", Message: "The setup persistence retry is unconfirmed. Refresh the original job before another action."}
}
