package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type orphanCandidate struct {
	owner         seam.SurfaceEndpoint
	identity      seam.HostProcessIdentity
	identityKnown bool
	binding       seam.BindingCoordinate
	ordinary      bool
	native        bool
	nativeValid   bool
	authority     *seam.AttemptAuthority
	decision      seam.ContinuationDecision
	session       seam.ProviderSession
}

func orphanRequestJSON(req seam.OrphanInspectRequest) ([]byte, error) {
	return json.Marshal(struct {
		Request  seam.OrphanInspectRequest
		Endpoint seam.SurfaceEndpoint
	}{req, req.Endpoint})
}

func loadOrphanTx(ctx context.Context, q catalogReader, req seam.OrphanInspectRequest) (orphanCandidate, error) {
	var c orphanCandidate
	if _, err := validateAttachmentTx(ctx, q, req.AttachmentCoordinate); err != nil {
		return c, err
	}
	head, err := coordinateTx(ctx, q, req.ConversationID)
	if err != nil {
		return c, err
	}
	if head.HeadID != req.ExpectedHeadID || head.Generation != req.ExpectedGeneration {
		return c, journalError(seam.CodeGenerationStale, "orphan_head_changed", "The saved conversation changed. Refresh before checking its owner.")
	}
	d, found, err := joinDispatchIntent(ctx, req.OperationID)
	if err != nil {
		return c, err
	}
	if !found {
		return c, orphanHeld("dispatch_missing", "The exact retained request is unavailable.")
	}
	if d.ConversationID != string(req.ConversationID) || d.ExpectedHeadID != string(req.ExpectedHeadID) || d.ExpectedGeneration != req.ExpectedGeneration || !d.Active {
		return c, orphanHeld("dispatch_not_active_at_head", "This request no longer owns the selected conversation head.")
	}
	originRaw, acceptedRaw, commandRaw := d.OriginJSON, d.AcceptedJSON, d.CommandJSON
	var origin struct {
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if err = json.Unmarshal([]byte(originRaw), &origin); err != nil {
		return c, err
	}
	c.owner = origin.Endpoint
	if _, err = endpointStateTx(ctx, q, c.owner); err != nil {
		return c, err
	}
	c.identity, c.identityKnown, err = endpointProcessTx(ctx, q, c.owner)
	if err != nil {
		return c, err
	}
	var accepted struct {
		OperationID     seam.OpaqueID          `json:"operation_id"`
		ConversationID  seam.OpaqueID          `json:"conversation_id"`
		SelectedBinding seam.BindingCoordinate `json:"selected_binding"`
	}
	var command struct {
		ExecutionMode  seam.ExecutionMode `json:"execution_mode"`
		ModelBindingID seam.OpaqueID      `json:"model_binding_id"`
	}
	if err = json.Unmarshal([]byte(acceptedRaw), &accepted); err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(commandRaw), &command); err != nil {
		return c, err
	}
	if accepted.OperationID != req.OperationID || accepted.ConversationID != req.ConversationID {
		return c, orphanHeld("accepted_coordinate_invalid", "The retained acceptance does not match this request.")
	}
	c.binding = accepted.SelectedBinding
	c.ordinary = command.ExecutionMode == seam.ExecutionModeOrdinary && c.binding.ExecutionMode == seam.ExecutionModeOrdinary && command.ModelBindingID != "" && command.ModelBindingID == c.binding.ModelBindingID
	if !c.ordinary {
		var nativeAccepted seam.Accepted
		var nativeCommand seam.SendCommand
		if json.Unmarshal([]byte(acceptedRaw), &nativeAccepted) != nil || json.Unmarshal([]byte(commandRaw), &nativeCommand) != nil || nativeAccepted.OperationID != req.OperationID || nativeAccepted.ConversationID != req.ConversationID || nativeAccepted.CommandID != nativeCommand.CommandID || nativeCommand.ConversationID != req.ConversationID || nativeCommand.ConversationHeadID != req.ExpectedHeadID || nativeCommand.ExpectedConversationGeneration != req.ExpectedGeneration || !validAcceptedSendSelection(nativeCommand, nativeAccepted) || nativeAccepted.State != seam.AcceptanceAccepted || nativeAccepted.ConversationHeadID != req.ExpectedHeadID || nativeAccepted.ExpectedConversationGeneration != req.ExpectedGeneration || nativeAccepted.SelectedBinding.ExecutionMode != nativeCommand.ExecutionMode {
			return c, orphanHeld("accepted_coordinate_invalid", "The retained native acceptance does not match this request.")
		}
		if err := qualifyNativeOrphanTx(ctx, q, req, nativeAccepted, nativeCommand, c.binding, nativeCommand.ExecutionMode, &c); err != nil {
			return c, err
		}
		c.native = true
	}
	competing, err := joinCompetingActiveDispatches(ctx, req.ConversationID, req.OperationID)
	if err != nil {
		return c, err
	}
	if competing != 0 {
		return c, orphanHeld("competing_dispatch", "Another request owns this conversation.")
	}
	return c, nil
}

func (s *Store) readOrphan(ctx context.Context, req seam.OrphanInspectRequest) (orphanCandidate, error) {
	return loadOrphanTx(ctx, nil, req)
}

func (s *Store) InspectOrphan(ctx context.Context, req seam.OrphanInspectRequest) (seam.OrphanInspection, error) {
	c, err := s.readOrphan(ctx, req)
	if err != nil {
		return seam.OrphanInspection{}, err
	}
	observation := s.observeOwner(ctx, c)
	current, err := loadOrphanTx(ctx, nil, req)
	if err != nil {
		return seam.OrphanInspection{}, err
	}
	if !sameOrphanCandidate(current, c) {
		return seam.OrphanInspection{}, orphanHeld("owner_changed", "The retained owner changed during inspection.")
	}
	if req.Recovery != nil {
		if _, err = s.ValidateWorkerRecoveryInvocationTx(ctx, nil, *req.Recovery, true); err != nil {
			return seam.OrphanInspection{}, err
		}
		if err = validateRecoveryInspectCommand(*req.Recovery, req.OperationID); err != nil {
			return seam.OrphanInspection{}, err
		}
		if _, _, err = validateRecoverySourcePrincipal(ctx, nil, req.Recovery.Actor, req.OperationID); err != nil {
			return seam.OrphanInspection{}, err
		}
	}
	purpose := "inspection"
	if c.native {
		purpose = "native_inspection"
	}
	view, err := saveOrphanObservationTx(ctx, nil, req, c, observation, purpose)
	if err != nil {
		return view, err
	}
	s.log.Info("conversation.orphan.owner_observed", "module", "conversation", "operation_id", req.OperationID, "conversation_id", req.ConversationID, "head_id", req.ExpectedHeadID, "generation", req.ExpectedGeneration, "owner_endpoint_id", c.owner.EndpointID, "observation_id", view.ObservationID, "owner_state", observation.State, "reason", observation.Reason, "release_allowed", view.ReleaseAllowed, "remote_outcome", "unknown")
	return view, nil
}

func saveOrphanObservationTx(_ context.Context, _ *ledger.WriteTx, req seam.OrphanInspectRequest, c orphanCandidate, o seam.HostProcessObservation, purpose string) (seam.OrphanInspection, error) {
	view := seam.OrphanInspection{ObservationID: seam.NewOpaqueID(), OperationID: req.OperationID, ConversationID: req.ConversationID, HeadID: req.ExpectedHeadID, Generation: req.ExpectedGeneration, Owner: o, RemoteOutcome: "unknown", ReleaseAction: "", ReleaseAllowed: c.ordinary && c.identityKnown && o.State == "dead"}
	if c.native && c.nativeValid {
		view.ReleaseAction = "abandon_native"
		view.ReleaseAllowed = c.identityKnown && o.State == "dead"
	}
	switch {
	case c.native && c.nativeValid && view.ReleaseAllowed:
		view.Message = "The original host process has ended. You can abandon the local native request; the remote result and external effects remain unknown."
	case c.native && c.nativeValid:
		view.Message = "The native request remains held until two exact dead-owner observations are available."
	case !c.ordinary:
		view.Message = "This request uses native execution. Use its provider recovery controls; ordinary hold release is unavailable."
	case o.State == "alive":
		view.Message = "The original host process is still running. Its request remains held."
	case view.ReleaseAllowed:
		view.Message = "The original host process has ended. You can release the local hold, but the remote result and external effects remain unknown."
	default:
		view.Message = "The original host process cannot be verified. The request remains held; you can check again or open another conversation."
	}
	requestJSON, err := orphanRequestJSON(req)
	if err != nil {
		return view, err
	}
	orphanMem.mu.Lock()
	orphanMem.observations[view.ObservationID] = orphanObservationRecord{OperationID: req.OperationID, ConversationID: req.ConversationID,
		HeadID: req.ExpectedHeadID, Generation: req.ExpectedGeneration, AttachmentID: req.AttachmentID, RequestJSON: string(requestJSON),
		Owner: c.owner, Identity: c.identity, Observation: o, View: view, Purpose: purpose}
	orphanMem.mu.Unlock()
	return view, nil
}

var _ seam.OrphanRecovery = (*Store)(nil)
