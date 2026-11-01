package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InspectWorkerOperation reads retained state under one actor-qualified
// snapshot. A child admission operation is reported as such, never silently
// substituted for its later accepted provider invocation.
func (s *Store) InspectWorkerOperation(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (seam.WorkerControlInspection, error) {
	out := seam.WorkerControlInspection{RequestedOperationID: operation}
	if s == nil || s.homes == nil {
		return out, admissionProtocol("worker_query_store_unavailable", "Retained worker inspection is unavailable. This query issued no control action.")
	}
	if !boundedIdentity(string(operation), 512) {
		return out, admissionProtocol("worker_query_operation", "Query requires an exact bounded operation ID.")
	}
	if err := validateLiveControlActorRead(ctx, actor); err != nil {
		return out, err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, operation)
	if err == nil {
		out.IdentityKind = "accepted_operation"
		if origin.Work != nil {
			out.WorkOriginID, out.OriginOperationID = origin.Work.WorkOriginID, origin.Work.OriginOperationID
		}
		return inspectAcceptedWorker(ctx, out, accepted, s.transcriptFiles)
	}
	if admissionErrorCause(err) != "live_control_operation_missing" {
		return out, err
	}
	rec, found, err := s.childOriginByOperation(operation)
	if err != nil {
		return out, err
	}
	if !found {
		if obs, ok, resErr := s.childResultByInvocationOperation(operation); resErr != nil {
			return out, resErr
		} else if ok {
			s.log.Info("conversation.worker_query.answered_from_child_result", "module", "conversation", "operation_id", operation, "child_origin_id", obs.ChildWorkOriginID, "outcome", obs.Outcome)
			out.OriginOperationID = operation
			return inspectFromChildResult(out, obs), nil
		}
		return out, seam.TypedError{Code: "ERR-WORKER-CONTROL-TARGET-MISSING", Phase: seam.PhaseValidation,
			Message:         "No accepted operation or child admission with that ID is retained. Use child status to obtain the actual invocation operation ID.",
			UnderlyingCause: seam.UnderlyingCause{Source: "conversation.worker_query", Type: "operation_not_found"}}
	}
	child := rec.Admission
	out.WorkOriginID = child.WorkOriginID
	out.IdentityKind, out.OriginOperationID, out.Conversation = "child_origin", operation, child.Child
	invocation, err := readWorkInvocation(ctx, child.WorkOriginID)
	if isWorkInvocationMissing(err) {
		results, resErr := s.childResultsOf(child.WorkOriginID)
		if resErr != nil {
			return out, resErr
		}
		if len(results) > 0 {
			s.log.Info("conversation.worker_query.answered_from_child_result", "module", "conversation", "operation_id", operation, "child_origin_id", child.WorkOriginID, "outcome", results[len(results)-1].Outcome)
			answered := inspectFromChildResult(out, results[len(results)-1])
			answered.IdentityKind = "child_origin"
			return answered, nil
		}
		out.State, out.Reason = "admitted_no_provider_invocation", "child_admission_is_not_provider_acceptance"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	return inspectAcceptedWorker(ctx, out, invocation.Invocation.Accepted, s.transcriptFiles)
}

func inspectAcceptedWorker(ctx context.Context, out seam.WorkerControlInspection, accepted seam.Accepted, fileStores ...*TranscriptFiles) (seam.WorkerControlInspection, error) {
	out.AcceptedOperationID, out.AcceptedCommandID, out.AcceptedReceiptID = accepted.OperationID, accepted.CommandID, accepted.ReceiptID
	out.Conversation = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID,
		HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	dispatch, found, err := joinDispatchIntent(ctx, accepted.OperationID)
	if err != nil {
		return out, err
	}
	if !found {
		return out, conversationMissing("worker_query_dispatch_missing")
	}
	out.State = dispatch.State
	out.RetainedActive = dispatch.Active
	// Reuse the validated result/receipt association without returning transcript
	// bodies or manufacturing a result from the mutable dispatch state.
	result, err := readAcceptedOperationResult(ctx, accepted, 0, fileStores...)
	if err != nil {
		return out, err
	}
	if result != nil {
		out.ResultAvailable, out.Outcome = true, result.Outcome
		out.Reason = "retained_terminal_result"
	} else {
		out.Reason = "retained_dispatch_state_is_not_liveness"
	}
	if out.IdentityKind == "child_origin" {
		out.Reason = "child_origin_related_to_accepted_operation"
	}
	return out, nil
}
