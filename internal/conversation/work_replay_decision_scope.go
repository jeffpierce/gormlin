package conversation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedDecisionScope follows only qualified committed successors. A gap is
// never replaced by a guess about a deleted or uncommitted conversation.
func (s *Store) retainedDecisionScope(ctx context.Context, target seam.ConversationCoordinate) (map[seam.OpaqueID]bool, []seam.ContextRollover, error) {
	scope := map[seam.OpaqueID]bool{}
	var chain []seam.ContextRollover
	for current := target.ConversationID; ; {
		if current == "" || scope[current] || len(scope) >= 64 {
			return nil, nil, fmt.Errorf("work replay: child successor chain is invalid or too long")
		}
		scope[current] = true
		rollover, err := s.ReadContextSuccessor(ctx, current)
		if err != nil {
			return nil, nil, err
		}
		if rollover.CommandID == "" {
			return scope, chain, nil
		}
		if rollover.Predecessor.ConversationID != current || rollover.Successor == nil {
			return nil, nil, fmt.Errorf("work replay: child successor is unavailable")
		}
		if err = validateCommittedRollover(ctx, rollover, target.StandingAgentID); err != nil {
			return nil, nil, err
		}
		chain = append(chain, rollover)
		current = rollover.Successor.ConversationID
	}
}

// Caller holds hub.mu and the transcript epoch lock; neither I/O nor hooks run.
func verifyRetainedDecisionScopeLocked(scope map[seam.OpaqueID]bool, chain []seam.ContextRollover) error {
	expected := make(map[seam.OpaqueID]seam.ContextRollover, len(chain))
	for _, record := range chain {
		expected[record.Predecessor.ConversationID] = record
	}
	for id := range scope {
		if err := rolloverReadIssueLocked(id); err != nil {
			return err
		}
		var current *rolloverRecord
		for _, key := range hub.rolloverOrder {
			record := hub.rollovers[key]
			if record != nil && record.view.Predecessor.ConversationID == id {
				if current != nil {
					return fmt.Errorf("work replay: child successor became ambiguous")
				}
				current = record
			}
		}
		want, existed := expected[id]
		if !existed && current == nil {
			continue
		}
		if !existed || current == nil || current.preparing || current.settling || !reflect.DeepEqual(current.view, want) {
			return fmt.Errorf("work replay: child successor changed during inspection")
		}
	}
	return nil
}
