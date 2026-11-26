package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// maxSpawnChain bounds the walk up the spawn chain; a chain this long is a cycle.
const maxSpawnChain = 32

// mayRule says whether the accepted agent may retry a run's tasks and rule on its
// holds: the agent that started the run (its conversation, or a context-rollover
// successor of it), and every agent above it in the spawn chain, or an agent with full authority. The
// chain is read at the moment of the ruling from the retained child admissions
// (each admitted child names the conversation that spawned it). A worker of the
// run is below the submitter, never above it, so it is not in the chain and
// cannot rule on its own hold. The operator is not an agent and never comes here.
// via names how the caller qualified, for the log.
func (s *Store) mayRule(ctx context.Context, run seam.ConversationCoordinate, accepted seam.Accepted) (ok bool, via string, err error) {
	// Full authority can rule across runs from a qualified primary turn.
	// The ordinary submitter and ancestor checks still apply to every caller.
	execution := tools.ExecutionContextFrom(ctx)
	if execution.AcceptedOrigin != nil && execution.AcceptedOrigin.ConversationID == accepted.ConversationID &&
		execution.StandingAgentID == accepted.StandingAgentID && execution.OperationID == accepted.OperationID {
		provenance, refusal := tools.PrimeMutationAuthority(ctx)
		s.log.Info("DAG full authority checked", "module", "dag", "receipt", true,
			"standing_agent_id", accepted.StandingAgentID, "conversation_id", accepted.ConversationID,
			"operation_id", execution.OperationID, "provenance", provenance, "provenance_cause", refusal, "allowed", refusal == "")
		if refusal == "" && provenance != "tool_face" {
			return true, provenance, nil
		}
	}
	seen := map[seam.OpaqueID]bool{}
	cur := run
	for depth := 0; depth < maxSpawnChain && cur.ConversationID != "" && !seen[cur.ConversationID]; depth++ {
		seen[cur.ConversationID] = true
		lineage, lineageErr := s.conversations.ReadInboxLineageWrite(ctx, cur)
		if lineageErr != nil {
			if depth == 0 {
				return false, "", lineageErr
			}
			// An ancestor that can no longer be read cannot vouch for the caller; keep climbing.
			s.log.Warn("DAG spawn chain ancestor unreadable", "module", "dag", "ancestor_conversation_id", cur.ConversationID, "depth", depth, "cause", diagnosticCause(lineageErr),
				"effect", "this ancestor is skipped; the walk continues above it")
			lineage = []seam.ConversationCoordinate{cur}
		}
		ids := []seam.OpaqueID{cur.ConversationID}
		for _, c := range lineage {
			if accepted.StandingAgentID == cur.StandingAgentID && accepted.ConversationID != "" && c.ConversationID == accepted.ConversationID {
				if depth == 0 {
					return true, "submitter", nil
				}
				return true, "ancestor", nil
			}
			ids = append(ids, c.ConversationID)
		}
		var next seam.ConversationCoordinate
		found := false
		for _, id := range ids {
			var spawnErr error
			if next, found, spawnErr = s.readSpawnParent(ctx, id); spawnErr != nil {
				return false, "", spawnErr
			}
			if found {
				break
			}
		}
		if !found {
			return false, "", nil
		}
		cur = next
	}
	if cur.ConversationID != "" {
		s.log.Warn("DAG spawn chain did not end", "module", "dag", "conversation_id", cur.ConversationID, "bound", maxSpawnChain, "effect", "the walk ends; the caller is refused")
	}
	return false, "", nil
}
func (s *Store) readSpawnParent(ctx context.Context, child seam.OpaqueID) (seam.ConversationCoordinate, bool, error) {
	if s.spawnParent != nil {
		return s.spawnParent(ctx, child)
	}
	return s.conversations.ReadSpawnParent(ctx, child)
}

// notYoursText names who may retry or rule, for a refusal.
const notYoursText = "Only the agent that started this run, an agent above it in the spawn chain, Prime or an agent with full authority in its own conversation, or the operator in Board or Jobs may do this. " + seam.StandingAgentFullAuthorityHelp
