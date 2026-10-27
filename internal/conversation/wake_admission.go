package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const wakeActionDiscriminator = "wake"

type canonicalWakeCommand struct {
	Action string `json:"action"`
	seam.WakeCreateCommand
	OriginalAttachment *canonicalAttachment `json:"original_attachment,omitempty"`
}

func canonicalizeWakeCommand(cmd seam.WakeCreateCommand) (seam.WakeCreateCommand, []byte, string, error) {
	var attachment *canonicalAttachment
	if cmd.OriginalAttachment != nil {
		a := cmd.OriginalAttachment
		attachment = &canonicalAttachment{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID,
			AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	canonical := canonicalWakeCommand{Action: wakeActionDiscriminator, WakeCreateCommand: cmd, OriginalAttachment: attachment}
	body, err := json.Marshal(canonical)
	if err != nil {
		return seam.WakeCreateCommand{}, nil, "", admissionProtocol("command_encoding", "The wake command could not be encoded.")
	}
	if len(body) > seam.MaxWorkCommandBytes {
		return seam.WakeCreateCommand{}, nil, "", admissionProtocol("command_bounds", "The wake command exceeds the bounded admission size.")
	}
	var normalized canonicalWakeCommand
	if err := json.Unmarshal(body, &normalized); err != nil {
		return seam.WakeCreateCommand{}, nil, "", admissionProtocol("command_encoding", "The wake command could not be normalized.")
	}
	frozen := normalized.WakeCreateCommand
	if normalized.OriginalAttachment != nil {
		a := normalized.OriginalAttachment
		frozen.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID,
			AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	if err := validateWakeShape(frozen); err != nil {
		return seam.WakeCreateCommand{}, nil, "", err
	}
	sum := sha256.Sum256(body)
	return frozen, body, hex.EncodeToString(sum[:]), nil
}

func validateWakeShape(cmd seam.WakeCreateCommand) error {
	ids := []seam.OpaqueID{cmd.CommandID, parentOriginValueWake(cmd), cmd.Source.ConversationID,
		cmd.Source.StandingAgentID, cmd.Source.HeadID, cmd.Destination.ConversationID,
		cmd.Destination.StandingAgentID, cmd.Destination.HeadID, cmd.Binding.ModelBindingID,
		cmd.Binding.AccountID, cmd.Binding.RouteInstanceID, cmd.Binding.RouteTypeID,
		seam.OpaqueID(cmd.Binding.CredentialReferenceID), cmd.Binding.CredentialSourceID, cmd.Binding.BillingLaneID}
	if cmd.RouteModel != nil {
		ids = append(ids, cmd.RouteModel.AccountID, cmd.RouteModel.RouteInstanceID, cmd.RouteModel.RouteTypeID,
			seam.OpaqueID(cmd.RouteModel.CredentialReference), cmd.RouteModel.BillingLaneID, cmd.RouteModel.ObservationID)
	}
	for _, id := range ids {
		if id != "" && !boundedIdentity(string(id), 512) {
			return admissionProtocol("identity_shape", "The wake command contains an invalid identity.")
		}
	}
	if cmd.CommandID == "" || cmd.ProducerRevision <= 0 || cmd.ExpectedConfigRevision == 0 ||
		cmd.Source.ConversationID == "" || cmd.Source.StandingAgentID == "" || cmd.Source.HeadID == "" ||
		cmd.Destination.ConversationID == "" || cmd.Destination.StandingAgentID == "" || cmd.Destination.HeadID == "" ||
		cmd.Source.Generation < 0 || cmd.Destination.Generation < 0 || (!validWakeSelection(cmd) && !emptyWakeSelection(cmd)) {
		return admissionProtocol("command_shape", "The wake command is incomplete or invalid.")
	}
	if cmd.ParentWorkOriginID != nil && !boundedIdentity(string(*cmd.ParentWorkOriginID), 512) {
		return admissionProtocol("parent_origin_shape", "The parent work origin identity is invalid.")
	}
	if cmd.Upstream != nil && (!boundedIdentity(string(cmd.Upstream.RunID), 512) ||
		!boundedIdentity(string(cmd.Upstream.TaskID), 512) || !boundedIdentity(string(cmd.Upstream.AttemptID), 512)) {
		return admissionProtocol("upstream_partial", "The upstream work coordinate must be complete.")
	}
	if cmd.OriginalAttachment != nil {
		a := cmd.OriginalAttachment
		if !boundedIdentity(string(a.AttachmentID), 512) || a.AttachmentRevision <= 0 ||
			!boundedIdentity(string(a.ConversationID), 512) || !boundedIdentity(string(a.Endpoint.EndpointID), 512) ||
			a.Endpoint.Generation <= 0 || !boundedIdentity(string(a.Endpoint.PrincipalID), 512) ||
			!boundedIdentity(string(a.Endpoint.HostID), 512) {
			return admissionProtocol("attachment_shape", "The original attachment coordinate is incomplete.")
		}
	}
	return nil
}

func emptyWakeSelection(cmd seam.WakeCreateCommand) bool {
	return cmd.Binding == (seam.WorkBindingIntent{}) && cmd.RouteModel == nil
}

func validWakeSelection(cmd seam.WakeCreateCommand) bool {
	if cmd.RouteModel != nil {
		return cmd.Binding == (seam.WorkBindingIntent{}) &&
			validWorkRouteSelection(cmd.RouteModel.RouteModelIntent) && cmd.RouteModel.ProvenanceValid() &&
			utf8.ValidString(cmd.RouteModel.VendorModelID) && len(cmd.RouteModel.VendorModelID) <= 512
	}
	return cmd.Binding.ModelBindingID != "" && cmd.Binding.AccountID != "" && cmd.Binding.RouteInstanceID != "" &&
		cmd.Binding.RouteTypeID != "" && cmd.Binding.CredentialReferenceID != "" && cmd.Binding.CredentialSourceID != "" &&
		cmd.Binding.BillingLaneID != "" && cmd.Binding.ExecutionMode.Valid() &&
		utf8.ValidString(cmd.Binding.VendorModelID) && cmd.Binding.VendorModelID != "" && len(cmd.Binding.VendorModelID) <= 512
}

func parentOriginValueWake(cmd seam.WakeCreateCommand) seam.OpaqueID {
	if cmd.ParentWorkOriginID == nil {
		return ""
	}
	return *cmd.ParentWorkOriginID
}

