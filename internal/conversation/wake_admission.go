package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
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

func (s *Store) AdmitWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand, hooks ...WakeAdmissionCommitHook) (out seam.WakeAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: wake admission refused", "module", "conversation", "command_id", safeLogID(input.CommandID),
				"producer_revision", input.ProducerRevision, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if len(hooks) > 1 {
		return out, admissionProtocol("wake_commit_hook_count", "Wake admission accepts at most one host commit hook.")
	}
	if input.InboxOrigin == "goal" && (len(hooks) != 1 || hooks[0] == nil) {
		return out, admissionProtocol("goal_inbox_binding", "Goal continuation requires its same-transaction goal binding.")
	}
	cmd, acceptedJSON, digest, err := canonicalizeWakeCommand(input)
	if err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	var replayCount int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM work_origins WHERE producer_key=? AND command_id=?", key, cmd.CommandID).Scan(&replayCount); err != nil {
		return out, err
	}
	out, err = s.admitWakeTx(ctx, tx, producer, cmd, acceptedJSON, digest, key)
	if err != nil {
		return out, err
	}
	var queueDepth int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM conversation_inbox i JOIN conversations c ON c.conversation_id=i.conversation_id WHERE c.standing_agent_id=? AND i.conversation_id=? AND i.state='pending'`,
		string(cmd.Destination.StandingAgentID), string(cmd.Destination.ConversationID)).Scan(&queueDepth); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if len(hooks) == 1 && hooks[0] != nil {
		if err = hooks[0](ctx, tx, out); err != nil {
			return out, err
		}
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation: wake admission committed", "module", "conversation", "receipt", true, "work_origin_id", out.WorkOriginID,
		"operation_id", out.OperationID, "conversation_id", out.Destination.ConversationID, "wake_sequence", out.WakeSequence,
		"frame_id", out.Frame.FrameID, "frame_sequence", out.Frame.ConversationSequence, "trace_id", out.TraceID,
		"config_revision", out.ConfigRevision, "queue_depth", queueDepth, "replayed", replayCount != 0)
	return out, nil
}

func validateProducerWake(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	if err := validateProducerWakeSource(ctx, tx, identity, cmd); err != nil {
		return err
	}
	if cmd.Destination.ConversationID != cmd.Source.ConversationID || cmd.Destination.StandingAgentID != cmd.Source.StandingAgentID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}

func validateProducerWakeSource(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	var principal seam.OpaqueID
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); errors.Is(err, sql.ErrNoRows) {
		return producerUnavailable("principal_missing")
	} else if err != nil {
		return err
	} else if principal != identity.PrincipalID {
		return producerUnavailable("principal_mismatch")
	}
	current, err := coordinateTx(ctx, tx, identity.ConversationID)
	if err != nil {
		return err
	}
	if identity.StandingAgentID != current.StandingAgentID || cmd.Source.StandingAgentID != current.StandingAgentID || cmd.Source.ConversationID != identity.ConversationID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}

func insertWakeWorkOrigin(ctx context.Context, tx *ledger.WriteTx, key string, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand, rootID seam.OpaqueID,
	acceptedJSON []byte, digest string, resultJSON []byte, result seam.WakeAdmission) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_origins(
		work_origin_id,origin_kind,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
		command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
		child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
		request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		string(result.WorkOriginID), wakeActionDiscriminator, key, identity.Kind, string(identity.ResourceID), string(identity.PrincipalID), string(identity.StandingAgentID), string(identity.ConversationID),
		string(cmd.CommandID), cmd.ProducerRevision, nullableOpaque(cmd.ParentWorkOriginID), string(cmd.Source.ConversationID), string(cmd.Source.StandingAgentID), string(cmd.Source.HeadID), cmd.Source.Generation,
		string(cmd.Destination.ConversationID), string(cmd.Destination.StandingAgentID), string(cmd.Destination.HeadID), cmd.Destination.Generation,
		nil, nil, nil, nil, string(rootID), cmd.ExpectedConfigRevision,
		digest, string(acceptedJSON), string(resultJSON), string(result.OperationID), string(result.TraceID), string(result.ReceiptID), result.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
