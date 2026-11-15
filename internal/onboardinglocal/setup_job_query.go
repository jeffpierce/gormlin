package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) readSetupForPrincipalOwned(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	if ctx == nil || invalidToken(string(principal), 128) || (operationID != "" && invalidToken(operationID, 128)) {
		return seam.LocalModelSnapshot{}, unavailableSetupJob()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	if m.trySetupPinRelease() {
		return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, Models: []seam.LocalModel{},
			ConfigurationError: "setup_release_pending", SetupReleasePending: true}, nil
	}
	var selected *SetupJobView
	retainedStore, err := m.readSetupJobStore()
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	retainedStamp, err := retainedStore.TryRetainedStamp(ctx)
	if errors.Is(err, jobfiles.ErrWriteUnconfirmed) {
		return m.setupPartialRecoverySnapshot(ctx, principal, operationID)
	}
	if err != nil {
		return seam.LocalModelSnapshot{}, unavailableSetupStorage()
	}
	live, ok := m.setupProjectionVersion()
	if !ok {
		return seam.LocalModelSnapshot{}, unavailableSetupStorage()
	}
	if operationID != "" {
		view, err := m.ReadSetupJob(ctx, principal, setupJobID(principal, operationID))
		if err != nil {
			return seam.LocalModelSnapshot{}, err
		}
		selected = &view
	} else {
		var selectedUnresolved bool
		retainedStamp, err = m.scanSetupJobs(ctx, func(job jobfiles.Job, archived bool, body setupJobBody) error {
			if body.PrincipalID != principal {
				return nil
			}
			view := m.projectSetupJob(job, archived, body)
			unresolved := setupRecoveryPending(view, view.CleanupUnconfirmed)
			if selected == nil || (unresolved && !selectedUnresolved) || (unresolved == selectedUnresolved && setupJobAfter(job.CreatedAt, job.ID, selected.CreatedAt, selected.JobID)) {
				selected, selectedUnresolved = &view, unresolved
			}
			return nil
		})
		if err != nil {
			return seam.LocalModelSnapshot{}, err
		}
	}
	revision, endpoint, model, err := m.embeddingConfig(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return seam.LocalModelSnapshot{}, ctx.Err()
		}
		snapshot := seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, Models: []seam.LocalModel{}, ConfigurationError: "config_unavailable"}
		if selected != nil {
			op := selected.Operation
			snapshot.Operation = &op
		}
		currentLive, ok := m.setupProjectionVersion()
		if !ok || currentLive != live || retainedStore.RetainedStamp() != retainedStamp {
			return seam.LocalModelSnapshot{}, unavailableSetupStorage()
		}
		return snapshot, nil
	}
	snapshot, err := m.setupSnapshot(ctx, "", revision, endpoint, model)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	// setupSnapshot's process-local latest selection is not principal scoped.
	snapshot.Operation, snapshot.OperationError = nil, ""
	if selected != nil {
		op := selected.Operation
		snapshot.Operation = &op
	}
	currentRevision, currentEndpoint, currentModel, configErr := m.embeddingConfig(ctx)
	if configErr != nil || currentRevision != revision || currentEndpoint != endpoint || currentModel != model {
		return seam.LocalModelSnapshot{}, unavailableSetupStorage()
	}
	currentLive, ok := m.setupProjectionVersion()
	if !ok || currentLive != live || retainedStore.RetainedStamp() != retainedStamp {
		return seam.LocalModelSnapshot{}, unavailableSetupStorage()
	}
	return snapshot, nil
}

func (m *Manager) cancelSetupForPrincipalOwned(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	m.mu.Lock()
	op := m.ops[setupJobID(principal, operationID)]
	live := op != nil && op.kind == "embedding_setup" && op.principalID == principal && op.id == operationID && op.setupJobID == setupJobID(principal, operationID)
	admitting := m.setupAdmissionJob == setupJobID(principal, operationID)
	m.mu.Unlock()
	if admitting && !live {
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup admission is still being confirmed; check again."}
	}
	if !live {
		return m.readSetupForPrincipalOwned(ctx, principal, operationID)
	}
	return m.cancelOperation(ctx, operationID, principal)
}
