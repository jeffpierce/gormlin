package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func samePullRequest(op *operation, model, bindingID string) bool {
	return op.kind == "pull" && op.model == model && op.bindingID == bindingID
}

func pullCommandConflict() error {
	return &Error{Cause: "target_mismatch", Message: "The pull command belongs to a different model or target."}
}

func (m *Manager) replay(ctx context.Context, commandID, model, bindingID string) (seam.LocalModelSnapshot, error, bool) {
	m.mu.Lock()
	existing := m.ops[commandID]
	if existing == nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, nil, false
	}
	matches := samePullRequest(existing, model, bindingID)
	m.mu.Unlock()
	if !matches {
		return seam.LocalModelSnapshot{}, pullCommandConflict(), true
	}
	snapshot, err := m.Read(ctx, commandID, bindingID)
	return snapshot, err, true
}
