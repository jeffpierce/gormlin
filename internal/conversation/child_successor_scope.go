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

// stageChildSuccessorScope lets a conversation that continued the child's
// parent act on that child: it follows the committed rollover links the host
// holds from the caller's conversation back to the owner's. A caller the links
// do not lead from is not the owner's continuation.
func (s *Store) stageChildSuccessorScope(ctx context.Context, caller, owner seam.WorkProducerIdentity) (*childSuccessorScope, error) {
	if caller.PrincipalID == "" || caller.PrincipalID != owner.PrincipalID || caller.StandingAgentID == "" || caller.StandingAgentID != owner.StandingAgentID {
		return nil, producerUnavailable("child_parent_scope")
	}
	seen := map[seam.OpaqueID]bool{}
	for current := caller.ConversationID; current != owner.ConversationID; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		seen[current] = true
		link, found := committedRolloverInto(current)
		cause := ""
		switch {
		case !found:
			cause = "no committed rollover continues into this conversation"
		case link.Endpoint.PrincipalID != "" && link.Endpoint.PrincipalID != caller.PrincipalID:
			cause = "the rollover into this conversation was made by a different principal"
		case seen[link.Predecessor.ConversationID]:
			cause = "the recorded links return to a conversation already walked"
		}
		if cause != "" {
			slog.Default().Info("conversation.child.successor_scope_refused", "module", string(seam.ModuleConversation),
				"caller_conversation_id", caller.ConversationID, "owner_conversation_id", owner.ConversationID, "ended_at", current,
				"rollover_command_id", link.CommandID, "cause", cause, "effect", "the caller is not the owner's continuation and cannot act on its child")
			return nil, producerUnavailable("child_parent_scope")
		}
		current = link.Predecessor.ConversationID
	}
	seen[owner.ConversationID] = true
	scope := &childSuccessorScope{store: s}
	for id := range seen {
		scope.ids = append(scope.ids, string(id))
	}
	sort.Strings(scope.ids)
	slog.Default().Info("conversation.child.successor_scope_staged", "module", string(seam.ModuleConversation),
		"caller_conversation_id", caller.ConversationID, "owner_conversation_id", owner.ConversationID, "conversations", len(scope.ids))
	return scope, nil
}
