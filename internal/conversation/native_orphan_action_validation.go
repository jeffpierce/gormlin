package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The source owner is the dead host that admitted Send, not the live endpoint
// from which the operator later inspected and abandoned that Send.
func validateNativeAbandonOriginalTx(ctx context.Context, q catalogReader, base seam.OrphanReleaseReply, value seam.NativeAbandonContext) (seam.SurfaceEndpoint, seam.HostProcessIdentity, seam.SendCommand, error) {
	var owner seam.SurfaceEndpoint
	var identity seam.HostProcessIdentity
	var command seam.SendCommand
	fail := func(cause, message string) (seam.SurfaceEndpoint, seam.HostProcessIdentity, seam.SendCommand, error) {
		return owner, identity, command, orphanHeld(cause, message)
	}
	var conversation, head, state, originRaw, acceptedRaw, commandRaw, commandID string
	var active bool
	var generation int
	if err := q.QueryRow(ctx, "SELECT conversation_id,expected_head_id,expected_generation,state,active,origin_json,accepted_json,command_json,command_id FROM dispatch_intents WHERE operation_id=?", base.OperationID).Scan(&conversation, &head, &generation, &state, &active, &originRaw, &acceptedRaw, &commandRaw, &commandID); err != nil {
		return owner, identity, command, err
	}
	if conversation != string(base.ConversationID) || head != string(base.HeadID) || generation != base.Generation || active || state != "abandoned_unknown" {
		return fail("native_abandon_dispatch_mismatch", "The original dispatch no longer matches its retained local disposition.")
	}
	var origin struct {
		Origin   *seam.AcceptedOrigin
		Endpoint seam.SurfaceEndpoint
	}
	var accepted seam.Accepted
	if len(originRaw) > maxJournalPayload || len(acceptedRaw) > maxJournalPayload || len(commandRaw) > maxJournalPayload || json.Unmarshal([]byte(originRaw), &origin) != nil || json.Unmarshal([]byte(acceptedRaw), &accepted) != nil || json.Unmarshal([]byte(commandRaw), &command) != nil || origin.Origin == nil {
		return fail("native_abandon_dispatch_invalid", "The original dispatch ownership and command evidence are inconsistent.")
	}
	if commandID == "" || commandID != string(command.CommandID) || command.CommandID == base.CommandID || accepted.CommandID != command.CommandID || accepted.OperationID != base.OperationID || accepted.ConversationID != base.ConversationID || accepted.ConversationHeadID != base.HeadID || accepted.ExpectedConversationGeneration != base.Generation || accepted.State != seam.AcceptanceAccepted || accepted.SelectedBinding != value.Authority.Binding || accepted.ReceiptID != value.Authority.ReceiptID || accepted.TraceID != value.Authority.TraceID || command.ConversationID != base.ConversationID || command.ConversationHeadID != base.HeadID || command.ExpectedConversationGeneration != base.Generation || command.ModelBindingID != accepted.SelectedBinding.ModelBindingID || command.ExecutionMode != seam.ExecutionModeNativeAgent || accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeNativeAgent || origin.Origin.ConversationID != base.ConversationID {
		return fail("native_abandon_dispatch_association", "The original accepted native Send does not match its retained authority.")
	}
	owner = origin.Endpoint
	var known bool
	var err error
	identity, known, err = endpointProcessTx(ctx, q, owner)
	if err != nil {
		return owner, identity, command, err
	}
	if !known {
		return fail("native_abandon_process_identity_missing", "The original host process identity is unavailable.")
	}
	return owner, identity, command, nil
}

// Read the recovery actor from its own persisted observation. Reconstructing
// this request from the original dead host's attachment would make recovery
// unreadable precisely when the operator reopens in a new host.
func readNativeAbandonRequestTx(ctx context.Context, q catalogReader, observationID string, base seam.OrphanReleaseReply) (seam.OrphanInspectRequest, error) {
	var raw string
	var saved struct {
		Request  seam.OrphanInspectRequest
		Endpoint seam.SurfaceEndpoint
	}
	if err := q.QueryRow(ctx, "SELECT request_json FROM orphan_observations WHERE observation_id=? AND operation_id=?", observationID, base.OperationID).Scan(&raw); err != nil {
		return saved.Request, err
	}
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &saved) != nil {
		return saved.Request, orphanHeld("native_abandon_request_invalid", "The retained recovery request is invalid.")
	}
	request := saved.Request
	request.Endpoint = saved.Endpoint
	if request.OperationID != base.OperationID || request.ConversationID != base.ConversationID || request.ExpectedHeadID != base.HeadID || request.ExpectedGeneration != base.Generation || request.AttachmentID == "" || request.AttachmentRevision <= 0 || request.Endpoint.EndpointID == "" || request.Endpoint.PrincipalID == "" {
		return request, orphanHeld("native_abandon_request_invalid", "The retained recovery request does not name this original operation.")
	}
	return request, nil
}

func validateNativeAbandonObservation(ctx context.Context, q catalogReader, observationID string, request seam.OrphanInspectRequest, owner seam.SurfaceEndpoint, identity seam.HostProcessIdentity, purpose string, actionAt time.Time) error {
	var savedRequest, savedOwnerRaw, savedIdentityRaw, savedPurpose, raw, result, attachmentID string
	if err := q.QueryRow(ctx, "SELECT request_json,owner_json,identity_json,purpose,observation_json,result_json,invoking_attachment_id FROM orphan_observations WHERE observation_id=? AND operation_id=? AND conversation_id=? AND head_id=? AND generation=?", observationID, request.OperationID, request.ConversationID, request.ExpectedHeadID, request.ExpectedGeneration).Scan(&savedRequest, &savedOwnerRaw, &savedIdentityRaw, &savedPurpose, &raw, &result, &attachmentID); err != nil {
		return orphanHeld("native_abandon_observation_missing", "The action references a missing exact host observation.")
	}
	for _, body := range []string{savedRequest, savedOwnerRaw, savedIdentityRaw, raw, result} {
		if len(body) > maxJournalPayload {
			return orphanHeld("native_abandon_observation_bounds", "The retained host observation exceeds its read bound.")
		}
	}
	expected, err := orphanRequestJSON(request)
	if err != nil {
		return err
	}
	var observed seam.HostProcessObservation
	var view seam.OrphanInspection
	var savedOwner seam.SurfaceEndpoint
	var savedIdentity seam.HostProcessIdentity
	if json.Unmarshal([]byte(savedOwnerRaw), &savedOwner) != nil || json.Unmarshal([]byte(savedIdentityRaw), &savedIdentity) != nil || json.Unmarshal([]byte(raw), &observed) != nil || json.Unmarshal([]byte(result), &view) != nil || savedRequest != string(expected) || attachmentID != string(request.AttachmentID) || savedPurpose != purpose || view.ObservationID != seam.OpaqueID(observationID) || view.OperationID != request.OperationID || view.ConversationID != request.ConversationID || view.HeadID != request.ExpectedHeadID || view.Generation != request.ExpectedGeneration || view.Owner != observed || view.ReleaseAction != "abandon_native" || !view.ReleaseAllowed || view.RemoteOutcome != "unknown" || savedOwner != owner || savedIdentity != identity || observed.State != "dead" || observed.ObservedAt.IsZero() || observed.ObservedAt.After(actionAt) {
		return orphanHeld("native_abandon_observation_invalid", "The action's host observation does not match its exact original owner and recovery request.")
	}
	return nil
}
