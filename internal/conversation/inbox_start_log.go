package conversation

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logInboxClaimOutcome records, at the claim decision point, why an inbox
// claim did not go ahead. None of these reach a person or an agent: the
// message pump (and work execution's rebase) re-reads the current pending
// items and tries again at once, so the line is the only trace of the race.
// The claim itself stays an exact compare: delivering a batch built from
// older input would send superseded text and mark the newer edit delivered.
func (s *Store) logInboxClaimOutcome(conversationID seam.OpaqueID, operationID seam.OpaqueID, items []seam.OpaqueID, err error) {
	if err == nil {
		return
	}
	cause := ""
	switch {
	case errors.Is(err, errInboxLifecycleChanged):
		cause = "inbox_lifecycle_changed"
	default:
		var typed seam.TypedError
		if !errors.As(err, &typed) {
			return
		}
		switch typed.UnderlyingCause.Type {
		case "inbox_batch_changed", "inbox_input_changed", "inbox_already_claimed":
			cause = typed.UnderlyingCause.Type
		default:
			return
		}
	}
	effect := "the claim was not made; the host re-reads the current pending messages and delivers those"
	if cause == "inbox_already_claimed" {
		effect = "the claim was not made; another delivery already owns this message, so it is not sent twice"
	}
	s.log.Info("conversation.inbox.claim_not_made", "module", "conversation", "decision_point", "inbox_claim",
		"conversation_id", conversationID, "operation_id", operationID, "item_ids", items,
		"cause", cause, "detail", err.Error(), "effect", effect)
}
