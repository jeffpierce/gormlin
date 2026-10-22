package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observation has already been requalified by effectiveAttemptTx through the
// actual opaque producer. Its source is historical evidence; retry must also
// prove that source still belongs to the latest accepted chain invocation.
func retrySelectedInvocationTx(ctx context.Context, store *conversation.Store, tx *ledger.WriteTx, origin seam.OpaqueID, observation seam.ChildResultObservation) (*conversation.QualifiedWorkInvocation, error) {
	latest, err := store.ReadLatestQualifiedWorkInvocationTx(ctx, tx, observation.Producer, origin)
	unadmitted := observation.Source.Kind == "admission_decision" || observation.Source.Kind == "unadmitted_stop"
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "work_invocation_missing" {
		if unadmitted {
			return nil, nil
		}
		return nil, held("retry_invocation_missing", "The selected retry source has no retained accepted invocation.")
	}
	if err != nil {
		return nil, err
	}
	if unadmitted || observation.ChildWorkOriginID != origin || latest.Invocation.Accepted.OperationID != observation.Source.OperationID ||
		(observation.InvocationID != "" && observation.InvocationID != latest.Invocation.InvocationID) {
		return nil, held("retry_source_stale", "The retry source does not name the latest accepted invocation of this attempt.")
	}
	return &latest, nil
}
