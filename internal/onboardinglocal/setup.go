package onboardinglocal

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) ReadSetup(ctx context.Context, operationID string) (seam.LocalModelSnapshot, error) {
	if operationID != "" && invalidToken(operationID, 128) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "The setup operation id is invalid."}
	}
	revision, endpoint, model, err := m.embeddingConfig(ctx)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	return m.setupSnapshot(ctx, operationID, revision, endpoint, model)
}

func (m *Manager) StartEmbeddingSetup(ctx context.Context, commandID string) (seam.LocalModelSnapshot, error) {
	if invalidToken(commandID, 128) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Setup requires a bounded command id."}
	}
	revision, endpoint, model, err := m.embeddingConfig(ctx)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	m.mu.Lock()
	if existing := m.ops[commandID]; existing != nil {
		if existing.kind != "embedding_setup" {
			m.mu.Unlock()
			return seam.LocalModelSnapshot{}, &Error{Cause: "command_conflict", Message: "That command id belongs to a different local-model operation."}
		}
		m.mu.Unlock()
		return m.setupSnapshot(ctx, commandID, revision, endpoint, model)
	}
	if m.closed {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "host_shutting_down", Message: "The local model host is shutting down."}
	}
	opCtx, cancel := context.WithCancel(m.ctx)
	m.seq++
	op := &operation{id: commandID, model: model, pullModel: model, endpoint: endpoint, revision: revision,
		kind: "embedding_setup", stage: "detect", ctx: opCtx, cancel: cancel, seq: m.seq, done: make(chan struct{}),
		view: seam.LocalModelOperation{OperationID: commandID, Kind: "embedding_setup", Stage: "detect", Model: model,
			Status: "queued", Endpoint: endpoint, ConfigRevision: revision, ObservedAt: now()}}
	m.ops[commandID] = op
	m.wg.Add(1)
	m.mu.Unlock()
	m.log.Info("onboarding Ollama embedding setup accepted", "operation_id", commandID, "config_revision", revision)
	go m.runEmbeddingSetup(op)
	return m.setupSnapshot(ctx, commandID, revision, endpoint, model)
}

func (m *Manager) embeddingConfig(ctx context.Context) (uint64, string, string, error) {
	if m.readEmbeddingConfig == nil {
		return 0, "", "", &Error{Cause: "config_unavailable", Message: "The configured embedding endpoint and model are unavailable."}
	}
	revision, endpoint, model, err := m.readEmbeddingConfig(ctx)
	if err != nil {
		return 0, "", "", &Error{Cause: "config_unavailable", Message: "The configured embedding endpoint and model could not be read."}
	}
	if revision == 0 || strings.TrimSpace(model) == "" || invalidToken(model, 256) {
		return 0, "", "", &Error{Cause: "config_unavailable", Message: "The configured embedding endpoint and model are incomplete."}
	}
	if _, _, err := setupEndpoint(endpoint); err != nil {
		return revision, endpoint, model, err
	}
	return revision, endpoint, model, nil
}

func (m *Manager) setupSnapshot(ctx context.Context, operationID string, revision uint64, endpoint, model string) (seam.LocalModelSnapshot, error) {
	observation := m.installer.observe(ctx, m, nil)
	_, scope, endpointErr := setupEndpoint(endpoint)
	if endpointErr != nil {
		return seam.LocalModelSnapshot{}, endpointErr
	}
	if scope == "external" {
		observation.state, observation.available = "not_applicable", false
	}
	state := m.setupMetadata(endpoint, model, revision, observation, "")
	snapshot := seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: revision,
		Endpoint: endpoint, Models: []seam.LocalModel{}, SetupState: state}
	m.mu.Lock()
	var op *operation
	if operationID != "" {
		op = m.ops[operationID]
		if op != nil && op.kind != "embedding_setup" {
			op = nil
		}
	} else {
		for _, candidate := range m.ops {
			if candidate.kind == "embedding_setup" && (op == nil || candidate.seq > op.seq) {
				op = candidate
			}
		}
	}
	if op != nil {
		view := op.view
		snapshot.Operation = &view
	} else if operationID != "" {
		snapshot.OperationError = "operation_not_found"
	}
	m.mu.Unlock()
	models, err := m.tagsAt(ctx, endpoint)
	if err != nil {
		state.DaemonState, state.EmbeddingState = "unreachable", "unknown"
		if state.Cause == "" || state.Cause == "observation_pending" {
			state.Cause = "endpoint_unavailable"
		}
		return snapshot, nil
	}
	snapshot.Models, snapshot.InventoryObserved = models, true
	snapshot.ObservedAt = now()
	state.DaemonState = "reachable"
	state.EmbeddingState, state.Digest = embeddingPresence(models, model)
	if state.EmbeddingState == "present" {
		state.Cause = ""
	} else if state.Cause == "" || state.Cause == "observation_pending" {
		state.Cause = "embedding_missing"
	}
	return snapshot, nil
}

func (m *Manager) setupMetadata(endpoint, model string, revision uint64, obs installObservation, cause string) *seam.LocalModelSetupState {
	_, scope, endpointErr := setupEndpoint(endpoint)
	if endpointErr != nil {
		scope, cause = "unknown", "invalid_endpoint"
	}
	if obs.cause != "" {
		cause = obs.cause
	}
	if scope == "external" {
		obs.state, obs.available, cause = "not_applicable", false, ""
	}
	return &seam.LocalModelSetupState{Platform: obs.platform, EndpointScope: scope, InstallState: obs.state,
		DaemonState: "unknown", EmbeddingState: "unknown", ConfiguredModel: model, Cause: cause,
		MinimumOS: obs.minimumOS, AppPath: obs.appPath, InstallAvailable: scope == "local" && obs.available,
		InstallEffects: append([]string(nil), obs.effects...)}
}

func embeddingPresence(models []seam.LocalModel, target string) (string, string) {
	if present, digest := embeddingPresent(models, target); present {
		return "present", digest
	}
	return "missing", ""
}

func embeddingPresent(models []seam.LocalModel, target string) (bool, string) {
	for _, model := range models {
		if canonicalModel(target) == canonicalModel(model.ID) && model.Digest != "" {
			return true, model.Digest
		}
	}
	return false, ""
}

func typedCause(err error, fallback string) string {
	var typed *Error
	if errors.As(err, &typed) && typed.Cause != "" {
		return typed.Cause
	}
	return fallback
}
