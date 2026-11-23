package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admission entered means the claim may already have an owner, even if the
// caller received an error. Only the untouched pre-admission path may abort.
// Either way the claim is decided here, in memory; a claim whose items are
// already gone (released by another owner) is simply done. The returned error
// is always nil, kept for the dispatch callers that still check it.
func (s *Store) settleInboxClaimAdmission(ctx context.Context, items []seam.OpaqueID, operation seam.OpaqueID, admissionEntered bool) error {
	if len(items) == 0 {
		return nil
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[*inboxClaimAttempt]bool{}
	for _, id := range items {
		r := f.inbox[id]
		if r == nil || r.claim == nil || r.claim.operation != operation || seen[r.claim] {
			continue
		}
		attempt := r.claim
		seen[attempt] = true
		if admissionEntered {
			s.finishInboxClaimLocked(ctx, f, attempt)
			continue
		}
		s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, attempt, "admission_not_entered")
	}
	return nil
}
