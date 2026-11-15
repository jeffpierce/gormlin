package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admission entered means the claim may already have an owner, even if the
// caller received an error. Only the untouched pre-admission path may abort.
func (s *Store) settleInboxClaimAdmission(ctx context.Context, items []seam.OpaqueID, operation seam.OpaqueID, admissionEntered bool) error {
	if len(items) == 0 {
		return nil
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	var attempt *inboxClaimAttempt
	for _, id := range items {
		r := f.inbox[id]
		if r == nil || r.claim == nil || r.claim.operation != operation || (attempt != nil && attempt != r.claim) {
			return inboxClaimRecoveryPending()
		}
		attempt = r.claim
	}
	if admissionEntered {
		s.finishInboxClaimLocked(ctx, f, attempt)
		return nil
	}
	if err := s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, attempt); err != nil {
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(attempt.conversation), 0)
		return errors.Join(inboxClaimRecoveryPending(), err)
	}
	return nil
}
