package onboardinglocal

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) setStatus(op *operation, status, cause string) {
	m.mu.Lock()
	if op.view.Status != "cancelled" && op.view.Status != "succeeded" && op.view.Status != "failed" {
		if op.cancelRequested && status == "running" {
			cause = "cancel_requested"
		}
		op.view.Status, op.view.Cause, op.view.ObservedAt = seam.LocalModelOperationStatus(status), cause, now()
		m.changed(op.id)
	}
	m.mu.Unlock()
}

func (m *Manager) progress(op *operation, digest string, completed, total int64) {
	m.mu.Lock()
	shouldLog := false
	if op.view.Status != "cancelled" && !op.cancelRequested {
		op.view.Digest, op.view.Completed, op.view.Total, op.view.ObservedAt = digest, completed, total, now()
		m.changed(op.id)
		if time.Since(op.lastProgress) >= 500*time.Millisecond || completed == total {
			op.lastProgress, shouldLog = time.Now(), true
		}
	}
	m.mu.Unlock()
	if shouldLog {
		m.log.Info("onboarding local model pull progress", "operation_id", op.id, "completed", completed, "total", total)
	}
}

func (m *Manager) fail(op *operation, cause string) {
	m.mu.Lock()
	if op.view.Status != "cancelled" {
		op.view.Status, op.view.Cause, op.view.ObservedAt = "failed", cause, now()
		m.changed(op.id)
	}
	m.mu.Unlock()
	m.log.Warn("onboarding local model pull failed", "effect", "the model was not downloaded; the operator sees the failure and can retry", "operation_id", op.id, "cause", cause, "receipt", true)
}

func (m *Manager) cancelled(op *operation) {
	m.mu.Lock()
	if op.view.Status != "cancelled" {
		interruptCause := "interrupted"
		if op.cancelRequested {
			interruptCause = "cancel_requested"
		}
		if m.ctx.Err() != nil {
			interruptCause = "host_shutdown"
		}
		op.view.Status, op.view.Cause, op.view.ObservedAt = "cancelled", interruptCause, now()
		m.changed(op.id)
	}
	m.mu.Unlock()
}

func (m *Manager) interruptedOrFailed(op *operation, err error) {
	if op.ctx.Err() != nil {
		m.interrupted(op)
		return
	}
	m.fail(op, cause(err))
}

func (m *Manager) interrupted(op *operation) { m.cancelled(op) }

func cause(err error) string {
	if err == nil {
		return "none"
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
