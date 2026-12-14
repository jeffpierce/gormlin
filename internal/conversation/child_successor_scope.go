package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildControlGuard first holds the scoped conversation leases and rechecks
// the child's saved assignment. check is an in-memory final step, and its
// returned release must run before the outer release and before any callbacks
// or I/O.
type ChildControlGuard func(context.Context) (check func() (func(), error), release func(), err error)

type childSuccessorScope struct {
	store     *Store
	ids       []string
	origin    seam.OpaqueID
	owner     seam.WorkProducerIdentity
	admission seam.ChildAdmission
	command   canonicalChildCommand
}

func childScopeUnavailable(cause error) error {
	return fmt.Errorf("child successor authority cannot be verified; refresh and retry: %w", cause)
}

// stageChildSuccessorScope lets the conversation that the child's saved owner
// currently leads to act on that child. The owner conversation is read from the
// child assignment; the destination is the last committed successor of that
// conversation. Only that destination, or the owner itself, is the child's
// chat. No ancestor is walked from the caller.
func (s *Store) stageChildSuccessorScope(ctx context.Context, caller, owner seam.WorkProducerIdentity) (*childSuccessorScope, error) {
	if caller.PrincipalID == "" || caller.PrincipalID != owner.PrincipalID || caller.StandingAgentID == "" || caller.StandingAgentID != owner.StandingAgentID {
		return nil, producerUnavailable("child_parent_scope")
	}
	ids := map[string]bool{string(owner.ConversationID): true}
	if caller.ConversationID != owner.ConversationID {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scope, chain, err := s.retainedDecisionScope(ctx, seam.ConversationCoordinate{ConversationID: owner.ConversationID, StandingAgentID: owner.StandingAgentID})
		if err != nil {
			return nil, err
		}
		destination := owner.ConversationID
		if len(chain) != 0 && chain[len(chain)-1].Successor != nil {
			destination = chain[len(chain)-1].Successor.ConversationID
		}
		if destination != caller.ConversationID {
			slog.Default().Info("conversation.child.successor_scope_refused", "module", string(seam.ModuleConversation),
				"caller_conversation_id", caller.ConversationID, "owner_conversation_id", owner.ConversationID,
				"destination_conversation_id", destination, "cause", "the caller is not the child owner's current successor destination",
				"effect", "the caller is a different chat and cannot act on this child")
			return nil, producerUnavailable("child_parent_scope")
		}
		for id := range scope {
			ids[string(id)] = true
		}
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	scope := &childSuccessorScope{store: s, ids: ordered}
	slog.Default().Info("conversation.child.successor_scope_staged", "module", string(seam.ModuleConversation),
		"caller_conversation_id", caller.ConversationID, "owner_conversation_id", owner.ConversationID, "conversations", len(ordered))
	return scope, nil
}
