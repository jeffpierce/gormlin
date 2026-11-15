package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/seam"

func setupConsentMatches(consent seam.LocalModelSetupConsent, revision uint64, endpoint, model string) bool {
	return consent.ConfigRevision == revision && consent.Endpoint == endpoint && consent.Model == model
}

// setupAction describes the next host effect, not a promise that the model
// can produce embeddings. Explicit remote rows are never pulled here.
func setupAction(state *seam.LocalModelSetupState) string {
	if state == nil || state.EmbeddingState == "present" || state.EmbeddingState == "remote" {
		return ""
	}
	if state.DaemonState == "reachable" && state.EmbeddingState == "missing" {
		return "pull"
	}
	if state.EndpointScope != "local" || state.DaemonState == "reachable" {
		return ""
	}
	if state.Cause == "owned_endpoint_unsupported" || state.Cause == "macos_custom_endpoint_manual" {
		return ""
	}
	if state.InstallState == "missing" && state.InstallAvailable {
		return "install"
	}
	if state.InstallState == "installed" && state.AppPath != "" {
		return "start"
	}
	return ""
}

func (m *Manager) setupStillApproved(op *operation) bool {
	revision, endpoint, model, err := m.embeddingConfig(op.ctx)
	if err != nil {
		if op.ctx.Err() != nil {
			m.interrupted(op)
		} else {
			m.fail(op, typedCause(err, "config_unavailable"))
		}
		return false
	}
	if !setupConsentMatches(op.consent, revision, endpoint, model) {
		m.fail(op, "setup_changed")
		return false
	}
	return true
}
