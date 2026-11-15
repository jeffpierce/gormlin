package onboardinglocal

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) waitForDaemon(op *operation, managedServe bool) bool {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if op.ctx.Err() != nil {
			m.interrupted(op)
			return false
		}
		revision, endpoint, model, err := m.embeddingConfig(op.ctx)
		if err != nil {
			if op.ctx.Err() != nil {
				m.interrupted(op)
			} else {
				m.fail(op, typedCause(err, "config_unavailable"))
			}
			return false
		}
		if err == nil {
			if !setupConsentMatches(op.consent, revision, endpoint, model) {
				m.fail(op, "setup_changed")
				return false
			}
			m.updateTarget(op, revision, endpoint, model)
			if _, err = m.tagsAt(op.ctx, endpoint); err == nil {
				return true
			}
		}
		if managedServe {
			m.mu.Lock()
			processEnded := op.process == nil
			m.mu.Unlock()
			if processEnded {
				m.fail(op, "daemon_start_failed")
				return false
			}
		}
		select {
		case <-op.ctx.Done():
			m.interrupted(op)
			return false
		case <-ticker.C:
		}
	}
}

func (m *Manager) setStage(op *operation, stage string, revision uint64, endpoint, model string) {
	m.mu.Lock()
	op.stage, op.revision, op.endpoint, op.model, op.pullModel = stage, revision, endpoint, model, model
	op.view.Stage, op.view.ConfigRevision, op.view.Endpoint, op.view.Model, op.view.ObservedAt = stage, revision, endpoint, model, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
}

func (m *Manager) updateTarget(op *operation, revision uint64, endpoint, model string) {
	m.mu.Lock()
	op.revision, op.endpoint, op.model, op.pullModel = revision, endpoint, model, model
	op.view.ConfigRevision, op.view.Endpoint, op.view.Model, op.view.ObservedAt = revision, endpoint, model, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
}

func (m *Manager) finishSetup(op *operation, status, cause, digest string) {
	m.mu.Lock()
	if op.cancelRequested || op.ctx.Err() != nil {
		status, cause, digest = "cancelled", "cancel_requested", ""
		if m.ctx.Err() != nil {
			cause = "host_shutdown"
		}
	}
	if op.view.Cause == "process_cleanup_unconfirmed" || op.setupPersistError {
		if status == "failed" {
			op.cleanupPreviousCause = cause
		}
		cause = op.view.Cause
	}
	op.view.Status, op.view.Cause, op.view.Digest, op.view.ObservedAt = seam.LocalModelOperationStatus(status), cause, digest, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
	m.log.Info("Ollama embedding setup completed", "operation_id", op.id, "status", status, "cause", cause, "config_revision", op.revision)
}
