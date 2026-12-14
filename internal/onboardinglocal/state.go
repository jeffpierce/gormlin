package onboardinglocal

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) setStatus(op *operation, status, cause string) {
	m.mu.Lock()
	changed := false
	if op.view.Status != "cancelled" && op.view.Status != "succeeded" && op.view.Status != "failed" {
		if op.cancelRequested && status == "running" {
			cause = "cancel_requested"
		}
		if op.view.Cause == "process_cleanup_unconfirmed" || op.setupPersistError {
			cause = op.view.Cause
		}
		op.view.Status, op.view.Cause, op.view.ObservedAt = seam.LocalModelOperationStatus(status), cause, now()
		m.bumpSetupProjection()
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.changedOperation(op)
	}
	_ = m.persistSetup(op)
}

func (m *Manager) progress(op *operation, digest string, completed, total int64) {
	m.mu.Lock()
	shouldLog := false
	changed := false
	if op.view.Status != "cancelled" && !op.cancelRequested {
		op.view.Digest, op.view.Completed, op.view.Total, op.view.ObservedAt = digest, completed, total, now()
		m.bumpSetupProjection()
		changed = true
		if time.Since(op.lastProgress) >= 500*time.Millisecond || completed == total {
			op.lastProgress, shouldLog = time.Now(), true
		}
	}
	m.mu.Unlock()
	if changed {
		m.changedOperation(op)
	}
	if shouldLog {
		_ = m.persistSetup(op)
		m.log.Info("onboarding local model pull progress", "operation_id", op.id, "completed", completed, "total", total)
	}
}

// fail ends op failed. detail is what the failing step adds to its WARN, such
// as the daemon polls' first and last failure (setup_run_state.go). A WARN
// with detail is setup giving up after reads it made as tries, whose lines
// are written at every level: so is this one (diag.LogRetryWarn).
func (m *Manager) fail(op *operation, cause string, detail ...any) {
	m.mu.Lock()
	m.endReadsLocked(op) // it ends: no further read of the server
	if op.cancelRequested || (op.ctx != nil && op.ctx.Err() != nil) {
		m.mu.Unlock()
		m.cancelled(op)
		return
	}
	changed := false
	if op.view.Status != "cancelled" {
		if op.view.Cause == "process_cleanup_unconfirmed" || op.setupPersistError {
			op.cleanupPreviousCause = cause
			cause = op.view.Cause
		}
		op.view.Status, op.view.Cause, op.view.ObservedAt = "failed", cause, now()
		m.bumpSetupProjection()
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.changedOperation(op)
	}
	_ = m.persistSetup(op)
	args := append([]any{"effect", "the model was not downloaded; the operator sees the failure and can retry",
		"operation_id", op.id, "cause", cause, "receipt", true}, detail...)
	if len(detail) > 0 {
		diag.LogRetryWarn(m.log, "onboarding local model pull failed", args...)
		return
	}
	m.log.Warn("onboarding local model pull failed", args...)
}

func (m *Manager) cancelled(op *operation) {
	m.mu.Lock()
	m.endReadsLocked(op) // it ends: no further read of the server
	changed := false
	if op.view.Status != "cancelled" {
		interruptCause := "interrupted"
		if op.cancelRequested {
			interruptCause = "cancel_requested"
		}
		if m.ctx.Err() != nil {
			interruptCause = "host_shutdown"
		}
		if op.view.Cause == "process_cleanup_unconfirmed" || op.setupPersistError {
			interruptCause = op.view.Cause
		}
		op.view.Status, op.view.Cause, op.view.ObservedAt = "cancelled", interruptCause, now()
		m.bumpSetupProjection()
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.changedOperation(op)
	}
	_ = m.persistSetup(op)
}

// interruptedOrFailed ends op cancelled when it was stopped, else failed with
// err's cause; a failed read of the server (probeTags) is named on the WARN.
func (m *Manager) interruptedOrFailed(op *operation, err error) {
	if op.ctx.Err() != nil {
		m.interrupted(op)
		return
	}
	m.fail(op, cause(err), probeFailed(err)...)
}

func (m *Manager) interrupted(op *operation) { m.cancelled(op) }

func cause(err error) string {
	if err == nil {
		return "none"
	}
	if typed := typedCause(err, ""); typed != "" {
		return typed
	}
	if strings.Contains(err.Error(), "status") {
		return "endpoint_rejected"
	}
	if strings.Contains(err.Error(), "stream") {
		return "stream_terminal_lost"
	}
	return "endpoint_unavailable"
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (m *Manager) baseSnapshot(revision uint64, endpoint, bindingID, id string) seam.LocalModelSnapshot {
	snap := seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: revision, Endpoint: endpoint, ModelBindingID: bindingID, Models: []seam.LocalModel{}}
	m.mu.Lock()
	op := m.ops[id]
	if op != nil {
		view := op.view
		snap.Operation = &view
	}
	m.mu.Unlock()
	if id != "" && op == nil {
		snap.OperationError = "operation_not_found"
	}
	return snap
}

func (m *Manager) snapshot(revision uint64, endpoint string, op *operation) seam.LocalModelSnapshot {
	m.mu.Lock()
	view := op.view
	m.mu.Unlock()
	return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: revision, Endpoint: endpoint, ModelBindingID: op.bindingID, Models: []seam.LocalModel{}, Operation: &view}
}
