package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InspectWorkerOperation reads retained state under one actor-qualified
// snapshot. A child admission operation is reported as such, never silently
// substituted for its later accepted provider invocation.
func (s *Store) InspectWorkerOperation(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (seam.WorkerControlInspection, error) {
	out := seam.WorkerControlInspection{RequestedOperationID: operation}
	if s == nil || s.ledger == nil {
		return out, admissionProtocol("worker_query_store_unavailable", "Retained worker inspection is unavailable. This query issued no control action.")
	}
	if !boundedIdentity(string(operation), 512) {
		return out, admissionProtocol("worker_query_operation", "Query requires an exact bounded operation ID.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err := validateLiveControlActorReadTx(ctx, tx, actor); err != nil {
		return out, err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, tx, operation)
	if err == nil {
		principal := origin.Endpoint.PrincipalID
		if origin.Work != nil {
			principal = origin.Work.Producer.PrincipalID
		}
		if principal == "" || principal != actor.PrincipalID {
			return out, admissionConflict("worker_query_principal", "The requested worker does not belong to this principal.")
		}
		out.IdentityKind = "accepted_operation"
		if origin.Work != nil {
			out.WorkOriginID, out.OriginOperationID = origin.Work.WorkOriginID, origin.Work.OriginOperationID
		}
		return inspectAcceptedWorkerTx(ctx, tx, out, accepted, s.transcriptFiles)
	}
	if admissionErrorCause(err) != "live_control_operation_missing" {
		return out, err
	}
	var key, raw string
	err = tx.QueryRow(ctx, `SELECT producer_key,work_origin_id,result_json FROM work_origins
	 WHERE operation_id=? AND principal_id=? AND origin_kind='child'`, operation, actor.PrincipalID).Scan(&key, &out.WorkOriginID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, seam.TypedError{Code: "ERR-WORKER-CONTROL-TARGET-MISSING", Phase: seam.PhaseValidation,
			Message:         "No accepted operation or child admission with that ID is retained for this principal. Use child status to obtain the actual invocation operation ID.",
			UnderlyingCause: seam.UnderlyingCause{Source: "conversation.worker_query", Type: "operation_not_found"}}
	}
	if err != nil {
		return out, err
	}
	var child seam.ChildAdmission
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &child) != nil || child.SchemaVersion != seam.ChildAdmissionSchema ||
		child.WorkOriginID != out.WorkOriginID || child.OperationID != operation || child.Producer.PrincipalID != actor.PrincipalID {
		return out, admissionProtocol("worker_query_child_receipt", "The retained child admission identity is inconsistent.")
	}
	out.IdentityKind, out.OriginOperationID, out.Conversation = "child_origin", operation, child.Child
	invocation, err := readWorkInvocationTx(ctx, tx, key, child.WorkOriginID)
	if isWorkInvocationMissing(err) {
		out.State, out.Reason = "admitted_no_provider_invocation", "child_admission_is_not_provider_acceptance"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	return inspectAcceptedWorkerTx(ctx, tx, out, invocation.Invocation.Accepted, s.transcriptFiles)
}

func inspectAcceptedWorkerTx(ctx context.Context, q catalogReader, out seam.WorkerControlInspection, accepted seam.Accepted, fileStores ...*TranscriptFiles) (seam.WorkerControlInspection, error) {
	out.AcceptedOperationID, out.AcceptedCommandID, out.AcceptedReceiptID = accepted.OperationID, accepted.CommandID, accepted.ReceiptID
	out.Conversation = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID,
		HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	var active int
	if err := q.QueryRow(ctx, `SELECT state,active FROM dispatch_intents WHERE operation_id=?`, accepted.OperationID).Scan(&out.State, &active); err != nil {
		return out, err
	}
	out.RetainedActive = active != 0
	// Reuse the validated result/receipt association without returning transcript
	// bodies or manufacturing a result from the mutable dispatch state.
	result, err := readAcceptedOperationResultTx(ctx, q, accepted, 0, fileStores...)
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
