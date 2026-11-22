package goals

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ContinuationHeldInProcess reports whether THIS process still holds the
// operation the decision's continuation was admitted to, and any inbox item
// that continuation was bound to. Operations and inbox items end with the
// process (opmem.go), so an operation or item the saved decision names but this
// process does not hold died with the previous one: no terminal boundary will
// ever decide it, and Resume must bind a fresh continuation instead of waiting
// on it.
func (s *Store) ContinuationHeldInProcess(d seam.GoalContinuationDecision) (operation, inboxItem bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.Admission != nil {
		_, operation = s.ops.snapshots[d.Admission.OperationID]
		if _, held := s.ops.bindings[d.Admission.InboxItemID]; held {
			inboxItem = true
		}
	}
	if d.InboxBinding != nil {
		if _, held := s.ops.bindings[d.InboxBinding.InboxItemID]; held {
			inboxItem = true
		}
	}
	for _, item := range d.ExistingInboxItems {
		if _, held := s.ops.bindings[item]; held {
			inboxItem = true
		}
	}
	return operation, inboxItem
}

// ResumeBoundaryDecision returns the decision the exact Resume command's
// boundary recorded, or nil when that command recorded none (the goal changed
// first, or the saved wake was restored instead). It reads and writes nothing
// else, so an outcome can be reported without evaluating the boundary again.
func (s *Store) ResumeBoundaryDecision(ctx context.Context, goalID, commandID seam.OpaqueID) (*seam.GoalContinuationDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.load(goalID)
	if err != nil {
		return nil, err
	}
	for i := len(g.body.Decisions) - 1; i >= 0; i-- {
		if d := g.body.Decisions[i]; d.BoundaryCommandID == commandID && d.BoundaryOperationID == "" {
			g.normalizeDecision(&d)
			return &d, nil
		}
	}
	return nil, nil
}
