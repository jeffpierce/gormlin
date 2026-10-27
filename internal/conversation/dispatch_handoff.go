package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type dispatchHandoff struct {
	state, cause, compactionState, providerAttemptState string
	attempt                                             seam.OpaqueID
	possibleEffect                                      bool
}

// One handoff decision serves interrupted settlement, inbox recovery and legacy
// adoption. possibleEffect records evidence, not the inbox disposition alone.
// Native compaction precedes normal usage admission: its in-process intent is
// possible-issued evidence even when there is no usage attempt to consult.
func dispatchHandoffTx(ctx context.Context, _ *ledger.WriteTx, operation, attempt seam.OpaqueID) (result dispatchHandoff, err error) {
	result = dispatchHandoff{state: "pending", cause: "recovered_before_provider_handoff", attempt: attempt}
	views, err := usageAttemptViews(ctx, operation, attempt)
	if err != nil {
		return result, err
	}
	for _, view := range views {
		if view.Attribution.OperationID != operation || (attempt != "" && view.Attribution.AttemptID != attempt) {
			return result, admissionProtocol("inbox_usage_association", "The retained usage markers do not belong to the original operation.")
		}
		if view.DispatchedAt != nil {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "delivered", "dispatch_observed_during_recovery", view.Attribution.AttemptID
		} else if result.state != "delivered" && view.EffectAt != nil {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "failed", "provider_handoff_uncertain", view.Attribution.AttemptID
		}
	}
	if attempt != "" && len(views) == 0 {
		// A retained association with missing evidence cannot prove no handoff.
		// Keep its known partial work as well as preventing inbox replay.
		result.possibleEffect = true
		result.state, result.cause = "failed", "provider_handoff_uncertain"
	}
	if state, ok := providerAttemptState(operation); ok {
		result.providerAttemptState = state
		result.possibleEffect = true
	}
	active, mode, found, err := dispatchStateOf(ctx, operation)
	if err != nil {
		return result, err
	}
	if !found && result.state == "pending" {
		result.state, result.cause = "failed", "provider_handoff_uncertain"
	}
	// Only a native accepted operation can create a native compaction intent.
	if mode == string(seam.ExecutionModeNativeAgent) {
		result.compactionState = compactionStateOf(operation)
	}
	switch result.compactionState {
	case "", seam.NativeCompactionRefused:
	case seam.NativeCompactionPending, seam.NativeCompactionUnknown, seam.NativeCompactionConfirmed:
		result.possibleEffect = true
	default:
		return result, admissionProtocol("inbox_compaction_outcome", "The retained native compaction outcome is invalid.")
	}
	if result.possibleEffect && result.state == "pending" {
		result.state, result.cause = "failed", "provider_handoff_uncertain"
	}
	if result.state != "pending" {
		return result, nil
	}
	if active {
		result.state, result.cause = "preparing", "inbox_owner_unsettled"
	}
	return result, nil
}
