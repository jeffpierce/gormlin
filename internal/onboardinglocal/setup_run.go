package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) runEmbeddingSetup(op *operation) {
	defer m.wg.Done()
	defer close(op.done)
	defer op.cancel()
	m.setStatus(op, "running", "")
	installed := false
	startedApp := false
	for {
		if op.ctx.Err() != nil {
			m.interrupted(op)
			return
		}
		revision, endpoint, model, err := m.embeddingConfig(op.ctx)
		if err != nil {
			m.fail(op, typedCause(err, "config_unavailable"))
			return
		}
		_, scope, _ := setupEndpoint(endpoint)
		m.updateTarget(op, revision, endpoint, model)
		state, models, observeErr := m.inspectTarget(op.ctx, endpoint, model)
		if observeErr == nil {
			if present, digest := embeddingPresent(models, model); present {
				currentRevision, currentEndpoint, currentModel, configErr := m.embeddingConfig(op.ctx)
				if configErr != nil {
					m.fail(op, typedCause(configErr, "config_unavailable"))
					return
				}
				if currentEndpoint != endpoint || currentModel != model {
					m.updateTarget(op, currentRevision, currentEndpoint, currentModel)
					continue
				}
				m.updateTarget(op, currentRevision, currentEndpoint, currentModel)
				m.finishSetup(op, "succeeded", "", digest)
				return
			}
		}
		if scope == "local" && !installed && state.InstallState == "missing" {
			if !state.InstallAvailable {
				m.fail(op, state.Cause)
				return
			}
			currentRevision, currentEndpoint, currentModel, configErr := m.embeddingConfig(op.ctx)
			if configErr != nil {
				m.fail(op, typedCause(configErr, "config_unavailable"))
				return
			}
			if currentEndpoint != endpoint || currentModel != model {
				m.updateTarget(op, currentRevision, currentEndpoint, currentModel)
				continue
			}
			m.updateTarget(op, currentRevision, currentEndpoint, currentModel)
			m.setStage(op, "install_download", currentRevision, currentEndpoint, currentModel)
			if err := m.installer.install(op.ctx, m, op); err != nil {
				m.interruptedOrFailed(op, err)
				return
			}
			installed = true
			continue
		}
		if scope == "local" && !startedApp && state.InstallState == "installed" && state.DaemonState != "reachable" && state.AppPath != "" {
			m.setStage(op, "install_launch", revision, endpoint, model)
			if err := m.installer.start(op.ctx, m, op, state.AppPath); err != nil {
				if _, probeErr := m.tagsAt(op.ctx, endpoint); probeErr != nil {
					m.fail(op, typedCause(err, "install_launch_failed"))
					return
				}
			}
			startedApp = true
		}
		if state.DaemonState != "reachable" {
			m.setStage(op, "reconnect", revision, endpoint, model)
			if !m.waitForDaemon(op, state.Platform == "windows" || state.Platform == "linux") {
				return
			}
			continue
		}
		checkRevision, checkEndpoint, checkModel, err := m.embeddingConfig(op.ctx)
		if err != nil {
			m.fail(op, typedCause(err, "config_unavailable"))
			return
		}
		if checkEndpoint != endpoint || checkModel != model {
			m.updateTarget(op, checkRevision, checkEndpoint, checkModel)
			continue
		}
		m.updateTarget(op, checkRevision, checkEndpoint, checkModel)
		m.setStage(op, "pull", checkRevision, checkEndpoint, checkModel)
		if err := m.pull(op); err != nil {
			m.interruptedOrFailed(op, err)
			return
		}
		latestRevision, latestEndpoint, latestModel, err := m.embeddingConfig(op.ctx)
		if err != nil {
			m.fail(op, typedCause(err, "config_unavailable"))
			return
		}
		if latestEndpoint != endpoint || latestModel != model {
			m.updateTarget(op, latestRevision, latestEndpoint, latestModel)
			continue
		}
		m.setStage(op, "verify", latestRevision, latestEndpoint, latestModel)
		verified, models, err := m.inspectTarget(op.ctx, latestEndpoint, latestModel)
		if err != nil || verified.DaemonState != "reachable" {
			if err == nil {
				err = &Error{Cause: "endpoint_unavailable"}
			}
			m.interruptedOrFailed(op, err)
			return
		}
		currentRevision, currentEndpoint, currentModel, currentErr := m.embeddingConfig(op.ctx)
		if currentErr != nil {
			m.fail(op, typedCause(currentErr, "config_unavailable"))
			return
		}
		if latestEndpoint != currentEndpoint || latestModel != currentModel {
			m.updateTarget(op, currentRevision, currentEndpoint, currentModel)
			continue
		}
		if present, digest := embeddingPresent(models, currentModel); present {
			m.finishSetup(op, "succeeded", "", digest)
			return
		}
		m.finishSetup(op, "failed", "embedding_missing", "")
		return
	}
}

func (m *Manager) inspectTarget(ctx context.Context, endpoint, model string) (*seam.LocalModelSetupState, []seam.LocalModel, error) {
	obs := m.installer.observe(ctx, m, nil)
	_, scope, err := setupEndpoint(endpoint)
	if err != nil {
		return m.setupMetadata(endpoint, model, 0, obs, "invalid_endpoint"), nil, err
	}
	if scope == "external" {
		obs.state, obs.available = "not_applicable", false
	}
	state := m.setupMetadata(endpoint, model, 0, obs, "")
	models, err := m.tagsAt(ctx, endpoint)
	if err != nil {
		state.DaemonState, state.EmbeddingState, state.Cause = "unreachable", "unavailable", "endpoint_unavailable"
		return state, nil, err
	}
	state.DaemonState = "reachable"
	state.EmbeddingState, state.Digest = embeddingPresence(models, model)
	return state, models, nil
}

func (m *Manager) waitForDaemon(op *operation, managedServe bool) bool {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if op.ctx.Err() != nil {
			m.interrupted(op)
			return false
		}
		revision, endpoint, model, err := m.embeddingConfig(op.ctx)
		if err == nil {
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
	m.changed(op.id)
	m.mu.Unlock()
}

func (m *Manager) updateTarget(op *operation, revision uint64, endpoint, model string) {
	m.mu.Lock()
	op.revision, op.endpoint, op.model, op.pullModel = revision, endpoint, model, model
	op.view.ConfigRevision, op.view.Endpoint, op.view.Model, op.view.ObservedAt = revision, endpoint, model, now()
	m.changed(op.id)
	m.mu.Unlock()
}

func (m *Manager) finishSetup(op *operation, status, cause, digest string) {
	m.mu.Lock()
	if op.cancelRequested || op.ctx.Err() != nil {
		status, cause, digest = "cancelled", "cancel_requested", ""
		if m.ctx.Err() != nil {
			cause = "host_shutdown"
		}
	}
	op.view.Status, op.view.Cause, op.view.Digest, op.view.ObservedAt = seam.LocalModelOperationStatus(status), cause, digest, now()
	m.changed(op.id)
	m.mu.Unlock()
	m.log.Info("Ollama embedding setup completed", "operation_id", op.id, "status", status, "cause", cause, "config_revision", op.revision)
}
