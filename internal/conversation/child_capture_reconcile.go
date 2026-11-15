package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcilePendingChildCapture reuses the pin created before the original CAS.
// A changed revision, different authority, unreadable replacement or old
// preimage remains unknown. Sync is outside projection locks; only the final
// revision check and in-memory projection are performed under the short pin.
func (s *Store) reconcilePendingChildCapture(ctx context.Context, root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand) error {
	lease, found, err := claimPendingChildCapture(ctx, root, producer, command)
	if err != nil || !found {
		return err
	}
	defer lease.release()
	snapshot, err := lease.snapshot()
	if err != nil {
		return err
	}
	hold := lease.entry.hold
	if hold == nil || hold.pin == nil || hold.store == nil || !s.homes.Jobs.SameAuthority(hold.store) {
		return pendingCaptureConflict()
	}
	if err = qualifyPendingCaptureAttempt(snapshot); err != nil {
		return fmt.Errorf("qualify pending child capture: %w", err)
	}
	childStates.mu.Lock()
	st := childStates.byRoot[root]
	childStates.mu.Unlock()
	if st == nil || st.authorityID != s.homes.Jobs.AuthorityID() {
		return pendingCaptureConflict()
	}
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(command.ChildWorkOriginID))
	if err != nil {
		return err
	}
	defer finishAfterStateNotifications(ctx, finish)
	claim, err := claimChildAttempt(ctx, s.homes.Jobs, hold.pin, snapshot.Attempted)
	if err != nil {
		return fmt.Errorf("verify pending child capture: %w", err)
	}
	if claim != nil {
		defer claim.Close()
	} else {
		confirmed, err := s.homes.Jobs.ConfirmActiveReplacement(ctx, snapshot.Attempted)
		if err != nil {
			return fmt.Errorf("verify pending child capture: %w", err)
		}
		if !confirmed {
			return pendingCaptureConflict()
		}
	}
	cleanup, err := projectClaimedPendingCapture(ctx, st, lease, snapshot, hold.pin, claim)
	if err != nil {
		return fmt.Errorf("finalize pending child capture: %w", err)
	}
	if cleanup != nil {
		cleanup()
	}
	notifyStateContext(ctx, seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	if s.log != nil {
		s.log.Info("conversation.child.capture_reconciled", "module", "conversation", "child_origin_id", command.ChildWorkOriginID, "result_id", snapshot.Observation.ResultID, "source_operation_id", snapshot.Observation.Source.OperationID, "effect", "exact saved result projected")
	}
	return nil
}
