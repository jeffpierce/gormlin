package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type dispatchHandoff struct {
	state                                        seam.InboxState
	cause, compactionState, providerAttemptState string
	attempt                                      seam.OpaqueID
	possibleEffect                               bool
}

// A message that may already have reached the provider is marked failed with
// the cause provider_handoff_unconfirmed and is never put back to pending: a
// second send would be a second paid turn for the same message. The person sees
// "it may already have reached the model" and can send it again themselves.
//
// One handoff decision serves interrupted settlement, inbox recovery and legacy
// adoption. possibleEffect records evidence, not the inbox disposition alone.
// Native compaction precedes normal usage admission: its in-process intent is
// possible-issued evidence even when there is no usage attempt to consult.
func readDispatchHandoff(ctx context.Context, operation, attempt seam.OpaqueID) (result dispatchHandoff, err error) {
	result = dispatchHandoff{state: "pending", cause: "recovered_before_provider_handoff", attempt: attempt}
	views, err := usageAttemptViews(ctx, operation, attempt)
	if err != nil {
		return result, err
	}
	for _, view := range views {
		if view.Attribution.OperationID != operation || (attempt != "" && view.Attribution.AttemptID != attempt) {
			return result, admissionProtocol("inbox_usage_association", "The retained usage markers do not belong to the original operation.")
		}
		if view.Attribution.Purpose == seam.PurposeContextCompaction || view.Attribution.Purpose == seam.PurposeMCPSampling {
			continue // This attempt did not carry the inbox input.
		}
		// DispatchedAt is a pre-send authorization, not proof of receipt.
		// Only positive evidence from the item's own attempt proves delivery.
		// Another turn in the same operation may predate this inbox item.
		if attempt != "" && view.DispatchedAt != nil && view.FinishedAt != nil && view.Outcome == string(seam.OutcomeCompleted) {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "delivered", "dispatch_observed_during_recovery", view.Attribution.AttemptID
		} else if result.state != "delivered" && (view.EffectAt != nil || view.DispatchedAt != nil) {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "failed", "provider_handoff_unconfirmed", view.Attribution.AttemptID
		}
	}
	if attempt != "" && len(views) == 0 {
		// A retained association with missing evidence cannot prove no handoff.
		// Keep its known partial work as well as preventing inbox replay.
		result.possibleEffect = true
		result.state, result.cause = "failed", "provider_handoff_unconfirmed"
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
		result.state, result.cause = "failed", "provider_handoff_unconfirmed"
	}
	// Only a native accepted operation can create a native compaction intent.
	if mode == string(seam.ExecutionModeNativeAgent) {
		result.compactionState = compactionStateOf(operation)
	}
	switch result.compactionState {
	case "", seam.NativeCompactionRefused:
	case seam.NativeCompactionPending, seam.NativeCompactionInterrupted, seam.NativeCompactionConfirmed:
		result.possibleEffect = true
	default:
		return result, admissionProtocol("inbox_compaction_outcome", "The retained native compaction outcome is invalid.")
	}
	if result.possibleEffect && result.state == "pending" {
		result.state, result.cause = "failed", "provider_handoff_unconfirmed"
	}
	if result.state != "pending" {
		return result, nil
	}
	if active {
		result.state, result.cause = "preparing", "inbox_owner_unsettled"
	}
	return result, nil
}
