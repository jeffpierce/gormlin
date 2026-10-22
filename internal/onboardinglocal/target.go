package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localTarget struct {
	bindingID string
	revision  uint64
	endpoint  string
	model     string
}

func matchesPulledModel(op *operation, observed string) bool {
	// Ollama's omitted tag is :latest. Keep the requested binding identity on
	// the operation/wire, while matching the daemon's explicit default tag.
	return canonicalModel(observed) == canonicalModel(op.pullModel)
}

func (m *Manager) target(ctx context.Context, bindingID string) (uint64, string, string, error) {
	if bindingID == "" {
		revision, endpoint, err := m.config(ctx)
		return revision, endpoint, "", err
	}
	if m.targetReader == nil {
		return 0, "", "", &Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	revision, endpoint, model, err := m.targetReader(ctx, bindingID)
	if err != nil {
		return 0, "", "", err
	}
	if revision == 0 || model == "" {
		return 0, "", "", &Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	if _, err := endpointURL(endpoint, "/api/tags"); err != nil {
		return 0, "", "", &Error{Cause: "invalid_endpoint", Message: "The selected local model endpoint is invalid."}
	}
	return revision, endpoint, model, nil
}

func (m *Manager) readInventory(ctx context.Context, operationID string, target localTarget) (seam.LocalModelSnapshot, error) {
	snapshot := m.baseSnapshot(target.revision, target.endpoint, target.bindingID, operationID)
	models, err := m.tags(ctx, target.endpoint)
	if err != nil {
		snapshot.InventoryError = "inventory_unavailable"
		m.log.Warn("onboarding local model inventory unavailable", "operation_id", operationID, "endpoint", target.endpoint, "model_binding_id", target.bindingID, "cause", err.Error())
		return snapshot, nil
	}
	snapshot.Models = models
	snapshot.InventoryObserved = true
	snapshot.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return snapshot, nil
}

func (m *Manager) targetUnavailable(operationID string) seam.LocalModelSnapshot {
	snapshot := seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, Models: []seam.LocalModel{}, InventoryError: "target_unavailable"}
	m.mu.Lock()
	if operation := m.ops[operationID]; operation != nil {
		view := operation.view
		snapshot.ConfigRevision, snapshot.Endpoint, snapshot.ModelBindingID = operation.revision, operation.endpoint, operation.bindingID
		snapshot.Operation = &view
	}
	m.mu.Unlock()
	return snapshot
}
