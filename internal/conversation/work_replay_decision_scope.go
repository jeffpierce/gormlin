package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedDecisionScope is the child's target conversation and every
// conversation the recorded committed rollover links continue it into. A link
// back to a conversation already walked ends the walk. The chain is the links
// followed, oldest first; the error is a failed successor read.
func (s *Store) retainedDecisionScope(ctx context.Context, target seam.ConversationCoordinate) (map[seam.OpaqueID]bool, []seam.ContextRollover, error) {
	scope := map[seam.OpaqueID]bool{}
	var chain []seam.ContextRollover
	for current := target.ConversationID; current != ""; {
		scope[current] = true
		rollover, err := s.ReadContextSuccessor(ctx, current)
		if err != nil {
			return nil, nil, err
		}
		if rollover.Phase != "committed" || rollover.Successor == nil || rollover.Successor.ConversationID == "" {
			return scope, chain, nil
		}
		next := rollover.Successor.ConversationID
		if scope[next] {
			noteRolloverOnce(slog.LevelWarn, "decision_scope_cycle\x00"+string(target.ConversationID)+"\x00"+string(next), "conversation.context_rollover.chain_returns",
				"conversation_id", target.ConversationID, "ended_at", current, "returns_to", next, "command_id", rollover.CommandID,
				"effect", "the child's work is read from the conversations walked so far")
			return scope, chain, nil
		}
		chain = append(chain, rollover)
		current = next
	}
	return scope, chain, nil
}
