package goals

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BindGoalContinuationInbox(ctx context.Context, binding seam.GoalContinuationInboxBinding) error {
	return s.BindGoalContinuationInboxTx(ctx, binding)
}

// BindGoalContinuationInboxTx records which inbox item carries a continuation
// decision. The transaction argument is retained only for callers that still
// pass one. The item index lives in process memory with the inbox itself; the
// decision keeps its own copy of the binding as history.
func (s *Store) BindGoalContinuationInboxTx(ctx context.Context, binding seam.GoalContinuationInboxBinding) error {
	if binding.GoalID == "" || binding.DecisionID == "" || binding.InboxItemID == "" {
		return fmt.Errorf("goals: exact goal continuation and inbox item are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.load(binding.GoalID)
	if err != nil {
		return err
	}
	idx := -1
	for i := range g.body.Decisions {
		if g.body.Decisions[i].DecisionID == binding.DecisionID {
			idx = i
		}
	}
	if idx < 0 {
		return fmt.Errorf("goals: goal %s has no continuation decision %s", binding.GoalID, binding.DecisionID)
	}
	decision := g.body.Decisions[idx]
	if decision.Outcome != seam.GoalBoundaryContinueReady || decision.ContinuationCommand == "" {
		return fmt.Errorf("goals: only an admitted continuation decision can own a new inbox item")
	}
	if decision.InboxBinding != nil {
		if *decision.InboxBinding == binding {
			return nil
		}
		return fmt.Errorf("goals: continuation decision already has a different inbox item")
	}
	if g.body.State != seam.GoalActive {
		return fmt.Errorf("%w: %s", ErrContinuationInactive, g.body.State)
	}
	if other, ok := s.ops.bindings[binding.InboxItemID]; ok {
		if other.DecisionID == binding.DecisionID {
			return nil
		}
		return fmt.Errorf("goals: inbox item is already bound to another goal decision")
	}
	g.body.Decisions[idx].InboxBinding = &binding
	if err = s.save(g); err != nil {
		return err
	}
	s.ops.bindings[binding.InboxItemID] = inboxBinding{GoalID: binding.GoalID, DecisionID: binding.DecisionID, GoalRevision: decision.GoalRevision,
		Command: decision.ContinuationCommand, InboxItemID: binding.InboxItemID, CreatedAt: time.Now().UTC()}
	return nil
}

func (s *Store) GoalForContinuationInboxItem(ctx context.Context, itemID seam.OpaqueID) (seam.GoalInboxAttribution, bool, error) {
	if itemID == "" {
		return seam.GoalInboxAttribution{}, false, fmt.Errorf("goals: exact inbox item id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.ops.bindings[itemID]
	if !ok {
		return seam.GoalInboxAttribution{}, false, nil
	}
	return seam.GoalInboxAttribution{GoalID: b.GoalID, DecisionID: b.DecisionID, CausalGoalRevision: b.GoalRevision,
		ContinuationCommandID: b.Command, InboxItemID: b.InboxItemID}, true, nil
}

func (s *Store) ListPendingGoalContinuationInboxes(ctx context.Context, principal, standing seam.OpaqueID, limit int) ([]seam.GoalContinuationInboxBinding, error) {
	if principal == "" || standing == "" {
		return nil, fmt.Errorf("goals: exact principal and standing-agent scope required")
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("goals: pending continuation page must be 1..100")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := make([]inboxBinding, 0, len(s.ops.bindings))
	for _, b := range s.ops.bindings {
		g, err := s.load(b.GoalID)
		if err != nil || g.body.StandingAgentID != standing {
			continue
		}
		admitted := false
		for _, d := range g.body.Decisions {
			if d.DecisionID == b.DecisionID {
				admitted = d.Admission != nil
			}
		}
		if !admitted {
			pending = append(pending, b)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].CreatedAt.Equal(pending[j].CreatedAt) {
			return pending[i].CreatedAt.Before(pending[j].CreatedAt)
		}
		return pending[i].InboxItemID < pending[j].InboxItemID
	})
	if len(pending) > limit {
		pending = pending[:limit]
	}
	out := make([]seam.GoalContinuationInboxBinding, 0, len(pending))
	for _, b := range pending {
		out = append(out, seam.GoalContinuationInboxBinding{GoalID: b.GoalID, DecisionID: b.DecisionID, InboxItemID: b.InboxItemID})
	}
	return out, nil
}
