package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readOrdinaryOrphanReleaseActionTx revalidates the existing ordinary release
// receipt as historical child evidence. It never asks the provider or changes
// the ledger; the remote result remains unknown.
func readOrdinaryOrphanReleaseActionTx(ctx context.Context, q catalogReader, sourceOperationID, receiptID seam.OpaqueID) (seam.OrphanReleaseReply, error) {
	var out seam.OrphanReleaseReply
	var raw, actionOperation, commandID, actionEndpointID, conversationID, actionAt, digest, source, prior, fresh string
	err := q.QueryRow(ctx, `SELECT a.result_json,a.operation_id,a.command_id,a.endpoint_id,a.conversation_id,a.created_at,a.request_digest,r.source_operation_id,r.prior_observation_id,r.fresh_observation_id
		FROM conversation_actions a JOIN orphan_releases r ON r.command_id=a.command_id
		WHERE a.action=? AND a.receipt_id=? AND r.source_operation_id=?`, orphanReleaseAction, string(receiptID), string(sourceOperationID)).Scan(&raw, &actionOperation, &commandID, &actionEndpointID, &conversationID, &actionAt, &digest, &source, &prior, &fresh)
	if errors.Is(err, sql.ErrNoRows) {
		return out, orphanHeld("ordinary_release_receipt_missing", "The retained ordinary owner-release receipt is unavailable.")
	}
	if err != nil {
		return out, err
	}
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &out) != nil {
		return out, orphanHeld("ordinary_release_receipt_invalid", "The retained ordinary owner-release receipt is invalid.")
	}
	created, err := time.Parse(time.RFC3339Nano, actionAt)
	if err != nil || created.IsZero() || source != string(sourceOperationID) || actionOperation != string(out.ActionOperationID) || commandID != string(out.CommandID) || conversationID != string(out.ConversationID) || out.OperationID != sourceOperationID || out.ReceiptID != receiptID || out.Outcome != "released_uncertain" || out.RemoteOutcome != "unknown" || out.HeadID == "" || out.Generation < 0 || !out.CreatedAt.Equal(created) {
		return out, orphanHeld("ordinary_release_receipt_identity", "The retained ordinary owner-release receipt does not match its source operation.")
	}
	if prior == "" || fresh == "" || prior == fresh {
		return out, orphanHeld("ordinary_release_observations_missing", "The ordinary release receipt does not retain both exact owner observations.")
	}
	var saved struct {
		Request  seam.OrphanInspectRequest `json:"Request"`
		Endpoint seam.SurfaceEndpoint      `json:"Endpoint"`
	}
	var requestRaw string
	if err = q.QueryRow(ctx, "SELECT request_json FROM orphan_observations WHERE observation_id=? AND operation_id=?", prior, string(sourceOperationID)).Scan(&requestRaw); err != nil {
		return out, orphanHeld("ordinary_release_request_missing", "The ordinary release request provenance is unavailable.")
	}
	if len(requestRaw) > maxJournalPayload || json.Unmarshal([]byte(requestRaw), &saved) != nil {
		return out, orphanHeld("ordinary_release_request_invalid", "The ordinary release request provenance is invalid.")
	}
	request := saved.Request
	request.Endpoint = saved.Endpoint
	if request.OperationID != sourceOperationID || request.ConversationID != out.ConversationID || request.ExpectedHeadID != out.HeadID || request.ExpectedGeneration != out.Generation || request.Endpoint.EndpointID == "" || request.Endpoint.PrincipalID == "" || actionEndpointID != string(request.Endpoint.EndpointID) {
		return out, orphanHeld("ordinary_release_request_mismatch", "The retained release request does not name this original operation.")
	}
	release := seam.OrphanReleaseCommand{OrphanInspectRequest: request, CommandID: out.CommandID, ObservationID: seam.OpaqueID(prior), AcknowledgeUncertainty: true}
	expected, err := actionDigest(orphanReleaseAction, seam.CatalogActionOwner{CommandID: out.CommandID, Endpoint: request.Endpoint}, release)
	if err != nil || expected != digest {
		return out, orphanHeld("ordinary_release_request_digest", "The retained release request differs from its immutable action digest.")
	}
	var originRaw string
	if err = q.QueryRow(ctx, "SELECT origin_json FROM dispatch_intents WHERE operation_id=?", string(sourceOperationID)).Scan(&originRaw); err != nil {
		return out, err
	}
	var origin struct {
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if len(originRaw) > maxJournalPayload || json.Unmarshal([]byte(originRaw), &origin) != nil || origin.Endpoint.EndpointID == "" {
		return out, orphanHeld("ordinary_release_owner_invalid", "The original ordinary owner endpoint is unavailable.")
	}
	identity, known, err := endpointProcessTx(ctx, q, origin.Endpoint)
	if err != nil || !known {
		if err != nil {
			return out, err
		}
		return out, orphanHeld("ordinary_release_owner_identity_missing", "The original ordinary owner identity is unavailable.")
	}
	if err = validateOrdinaryReleaseObservation(ctx, q, prior, request, origin.Endpoint, identity, "inspection", created); err != nil {
		return out, err
	}
	if err = validateOrdinaryReleaseObservation(ctx, q, fresh, request, origin.Endpoint, identity, "release_recheck", created); err != nil {
		return out, err
	}
	var frame string
	if err = q.QueryRow(ctx, "SELECT payload_json FROM conversation_frames WHERE conversation_id=? AND operation_id=? AND schema_version=? AND event_key=?", string(out.ConversationID), string(sourceOperationID), seam.SchemaOrphanReleased, orphanReleaseAction+":"+string(receiptID)).Scan(&frame); err != nil || frame != raw {
		return out, orphanHeld("ordinary_release_frame_mismatch", "The retained ordinary release frame is missing or differs from its action receipt.")
	}
	var state, terminalReason string
	var active bool
	var expectedHead string
	var expectedGeneration int
	if err = q.QueryRow(ctx, "SELECT state,active,expected_head_id,expected_generation,terminal_reason FROM dispatch_intents WHERE operation_id=?", string(sourceOperationID)).Scan(&state, &active, &expectedHead, &expectedGeneration, &terminalReason); err != nil {
		return out, err
	}
	if active || state != "abandoned_unknown" || terminalReason != "explicit_dead_owner_release_remote_unknown" || expectedHead != string(out.HeadID) || expectedGeneration != out.Generation {
		return out, orphanHeld("ordinary_release_dispatch_mismatch", "The retained ordinary dispatch is not durably abandoned at its accepted head.")
	}
	return out, nil
}

func validateOrdinaryReleaseObservation(ctx context.Context, q catalogReader, id string, request seam.OrphanInspectRequest, owner seam.SurfaceEndpoint, identity seam.HostProcessIdentity, purpose string, actionAt time.Time) error {
	var requestRaw, ownerRaw, identityRaw, observationRaw, resultRaw, savedPurpose, attachment string
	if err := q.QueryRow(ctx, "SELECT request_json,owner_json,identity_json,observation_json,result_json,purpose,invoking_attachment_id FROM orphan_observations WHERE observation_id=? AND operation_id=? AND conversation_id=? AND head_id=? AND generation=?", id, string(request.OperationID), string(request.ConversationID), string(request.ExpectedHeadID), request.ExpectedGeneration).Scan(&requestRaw, &ownerRaw, &identityRaw, &observationRaw, &resultRaw, &savedPurpose, &attachment); err != nil {
		return orphanHeld("ordinary_release_observation_missing", "The ordinary release action references a missing exact owner observation.")
	}
	for _, raw := range []string{requestRaw, ownerRaw, identityRaw, observationRaw, resultRaw} {
		if len(raw) > maxJournalPayload {
			return orphanHeld("ordinary_release_observation_bounds", "The retained ordinary owner observation exceeds its read bound.")
		}
	}
	expectedRequest, err := orphanRequestJSON(request)
	if err != nil {
		return err
	}
	var savedOwner seam.SurfaceEndpoint
	var savedIdentity seam.HostProcessIdentity
	var observation seam.HostProcessObservation
	var view seam.OrphanInspection
	if json.Unmarshal([]byte(ownerRaw), &savedOwner) != nil || json.Unmarshal([]byte(identityRaw), &savedIdentity) != nil || json.Unmarshal([]byte(observationRaw), &observation) != nil || json.Unmarshal([]byte(resultRaw), &view) != nil || requestRaw != string(expectedRequest) || savedPurpose != purpose || attachment != string(request.AttachmentID) || savedOwner != owner || savedIdentity != identity || view.ObservationID != seam.OpaqueID(id) || view.OperationID != request.OperationID || view.ConversationID != request.ConversationID || view.HeadID != request.ExpectedHeadID || view.Generation != request.ExpectedGeneration || view.Owner != observation || view.ReleaseAction != "" || !view.ReleaseAllowed || view.RemoteOutcome != "unknown" || observation.State != "dead" || observation.ObservedAt.IsZero() || observation.ObservedAt.After(actionAt) {
		return orphanHeld("ordinary_release_observation_mismatch", "The ordinary release action's owner observation does not match its immutable source.")
	}
	return nil
}

func resolveOrdinaryOrphanReleaseChildTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	accepted, target := stored.Invocation.Accepted, acceptedInvocationTarget(stored.Invocation)
	binding := accepted.SelectedBinding
	if accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeOrdinary || stored.Invocation.Result != nil {
		return admissionProtocol("child_result_ordinary_abandon_operation", "The ordinary local abandonment does not belong to this exact pending child invocation.")
	}
	release, err := readOrdinaryOrphanReleaseActionTx(ctx, q, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	if release.OperationID != out.Source.OperationID || release.ConversationID != target.ConversationID || release.HeadID != target.HeadID || release.Generation != target.Generation || accepted.SelectedBinding.ModelBindingID != binding.ModelBindingID || accepted.SelectedBinding.AccountID != binding.AccountID || accepted.SelectedBinding.RouteInstanceID != binding.RouteInstanceID || accepted.SelectedBinding.RouteTypeID != binding.RouteTypeID || accepted.SelectedBinding.VendorModelID != binding.VendorModelID || accepted.SelectedBinding.ExecutionMode != binding.ExecutionMode {
		return admissionProtocol("child_result_ordinary_abandon_authority", "The ordinary local abandonment receipt does not match the accepted child binding and target.")
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeUncertain, release.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction, Message: "The original local owner was released. The remote result and external effects remain unknown; explicitly acknowledge that outcome before retrying as a new task.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.orphan_release", Type: "ordinary_local_owner_abandoned_remote_unknown"}}
	return nil
}
