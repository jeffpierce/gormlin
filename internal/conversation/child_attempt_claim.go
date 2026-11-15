package conversation

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// claimChildAttempt reconciles only the original pinned attempt. Absence of a
// marker selects the existing successful-write/lost-ack path; all other
// failures retain the pending identity for retry.
func claimChildAttempt(ctx context.Context, jobs *jobfiles.Store, pin *jobfiles.FinalizationPin, attempted jobfiles.Job) (*jobfiles.UncertainWrite, error) {
	claim, frozen, archived, err := jobs.TryClaimUncertainWriteForPin(ctx, attempted.ID, pin)
	if errors.Is(err, jobfiles.ErrNoUncertainWrite) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if archived || !reflect.DeepEqual(frozen, attempted) {
		claim.Close()
		return nil, pendingCaptureConflict()
	}
	if err = claim.Sync(ctx, jobs); err != nil {
		claim.Close()
		return nil, err
	}
	return claim, nil
}
