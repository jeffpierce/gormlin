package onboardinglocal

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// setupOwnedRecoveryViews reports only this principal's live, owner-held
// recovery attempts. It is never a complete view of retained Jobs storage.
func (m *Manager) setupOwnedRecoveryViews(ctx context.Context, principal seam.OpaqueID, limit int) ([]SetupJobView, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	m.mu.Lock()
	epoch, ok := m.setupProjectionVersion()
	if !ok {
		m.mu.Unlock()
		return nil, unavailableSetupStorage()
	}
	// Keep only a bounded, deterministic prefix; resolving those entries
	// allows later attempts to become visible on another explicit refresh.
	ids := make([]string, 0, limit)
	add := func(id string) {
		if id == "" {
			return
		}
		at := sort.SearchStrings(ids, id)
		if at < len(ids) && ids[at] == id {
			return
		}
		if len(ids) == limit && at == len(ids) {
			return
		}
		ids = append(ids, "")
		copy(ids[at+1:], ids[at:])
		ids[at] = id
		if len(ids) > limit {
			ids = ids[:limit]
		}
	}
	for id, op := range m.ops {
		if op != nil && op.kind == "embedding_setup" && op.principalID == principal && op.setupJobID == id &&
			(op.setupAdmissionEnvelope != nil || op.setupStatusAttempt != nil) {
			add(id)
		}
	}
	for id, cold := range m.setupColdAttempts {
		if cold != nil && cold.principal == principal && cold.original.ID == id {
			add(id)
		}
	}
	m.mu.Unlock()
	views := make([]SetupJobView, 0, len(ids))
	for _, id := range ids {
		view, err := m.ReadSetupJob(ctx, principal, id)
		if err != nil {
			return nil, unavailableSetupStorage()
		}
		views = append(views, view)
	}
	current, valid := m.setupProjectionVersion()
	if ctx.Err() != nil || !valid || current != epoch {
		return nil, unavailableSetupStorage()
	}
	return views, nil
}

func (m *Manager) setupPartialRecoverySnapshot(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	views, err := m.setupOwnedRecoveryViews(ctx, principal, 100)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	snapshot := seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, Models: []seam.LocalModel{}, ConfigurationError: "setup_history_unconfirmed"}
	var selected *SetupJobView
	for i := range views {
		view := &views[i]
		if operationID != "" && operationID != view.OperationID {
			continue
		}
		if selected == nil || setupJobAfter(view.CreatedAt, view.JobID, selected.CreatedAt, selected.JobID) {
			selected = view
		}
	}
	if selected != nil {
		op := selected.Operation
		snapshot.Operation = &op
	}
	return snapshot, nil
}

func (m *Manager) setupPartialRecoveryPage(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (seam.LocalModelSetupJobsPage, error) {
	if cursor != "" {
		return seam.LocalModelSetupJobsPage{}, invalidSetupJobsCursor()
	}
	if limit == 0 {
		limit = 50
	}
	views, err := m.setupOwnedRecoveryViews(ctx, principal, limit)
	if err != nil {
		return seam.LocalModelSetupJobsPage{}, err
	}
	jobs := make([]seam.LocalModelSetupJob, 0, len(views))
	for _, view := range views {
		jobs = append(jobs, setupJobWire(view))
	}
	return seam.LocalModelSetupJobsPage{SchemaVersion: seam.OnboardingLocalModelsSchema, Jobs: jobs,
		ConfigurationError: "setup_history_unconfirmed", TotalExact: false}, nil
}
