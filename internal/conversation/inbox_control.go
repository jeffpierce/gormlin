package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Graceful worker input is addressed by accepted operation/conversation plus
// principal. Mutable control-registration and inventory snapshots are evidence,
// never admission authority for an ordinary conversation inbox.
func (s *Store) SubmitInboxControl(ctx context.Context, req seam.LiveControlBegin) (out seam.InboxControlSubmission, err error) {
	if req.CommandID == "" || req.Target.OperationID == "" || strings.TrimSpace(req.Text) == "" || !utf8.ValidString(req.Text) {
		return out, admissionProtocol("inbox_control_empty", "Steering needs an addressed operation and non-empty text.")
	}
	if req.Mode != "" && req.Mode != "graceful" && req.Mode != "forceful" {
		return out, admissionProtocol("inbox_control_mode", "Unknown steering mode.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = validateLiveControlActorTx(ctx, tx, req.Actor); err != nil {
		return out, err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, tx, req.Target.OperationID)
	if err != nil {
		return out, err
	}
	principal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	if principal == "" || principal != req.Actor.PrincipalID {
		return out, admissionProtocol("inbox_control_principal", "The addressed conversation belongs to another principal.")
	}
	endpoint := origin.Endpoint
	if req.Actor.Endpoint != nil {
		endpoint = *req.Actor.Endpoint
	} else {
		_, actorOrigin, e := readAcceptedDispatch(ctx, tx, req.Actor.OperationID)
		if e != nil {
			return out, e
		}
		endpoint = actorOrigin.Endpoint
	}
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, tx, endpoint, accepted.ConversationID)
	if err != nil {
		return out, err
	}
	out.Owner = seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: accepted.ConversationID}
	old, loadErr := loadLiveControlTx(ctx, tx, req.Actor, req.CommandID)
	if loadErr == nil {
		if old.Action != seam.LiveControlSteer || old.Text != req.Text || old.Target.OperationID != req.Target.OperationID {
			return out, admissionConflict("inbox_control_identity_reused", "This control identity already records different input.")
		}
		item, e := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=?", req.CommandID))
		if e != nil {
			return out, e
		}
		old.Replayed = true
		out.Command, out.Item = old, item
		return out, nil
	}
	if !errors.Is(loadErr, sql.ErrNoRows) {
		return out, loadErr
	}
	sequence, err := nextInboxSequenceTx(ctx, tx)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	itemOrigin, source := "agent", string(req.Actor.StandingAgentID)
	if req.Actor.Endpoint != nil {
		itemOrigin, source = "operator", ""
	}
	content := seam.TextContent(req.Text)
	cmd := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand}, CommandID: req.CommandID,
		StandingAgentID: accepted.StandingAgentID, ConversationID: accepted.ConversationID, ConversationHeadID: accepted.ConversationHeadID,
		ExpectedConversationGeneration: accepted.ExpectedConversationGeneration, MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: content, Stream: true, ModelBindingID: accepted.SelectedBinding.ModelBindingID, ExecutionMode: accepted.SelectedBinding.ExecutionMode}
	if accepted.SelectedRouteModel != nil {
		choice := accepted.SelectedRouteModel.RouteModelIntent
		cmd.RouteModel = &choice
		cmd.ModelBindingID = ""
	}
	body, err := json.Marshal(content)
	if err != nil {
		return out, err
	}
	send, err := json.Marshal(cmd)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_inbox(item_id,conversation_id,principal_id,origin,source_ref,content_json,send_json,state,revision,created_at,arrival_sequence)
		VALUES(?,?,?,?,?,?,?,'pending',1,?,?)`, req.CommandID, accepted.ConversationID, principal, itemOrigin, source, string(body), string(send), now.Format(time.RFC3339Nano), sequence)
	if err != nil {
		return out, err
	}
	// Retain the public control receipt/read/history surface, while its actual
	// pending and delivery state lives in the common inbox authority.
	target := req.Target
	target.Origin = origin
	out.Interrupt = req.Actor.Endpoint != nil
	if req.Actor.Endpoint == nil {
		child, e := childConversationTx(ctx, tx, accepted.ConversationID, principal)
		if e != nil {
			return out, e
		}
		out.Interrupt = child
	}

	target.PrincipalID = principal
	target.Conversation = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	target.Binding = accepted.SelectedBinding
	target.OperationID = accepted.OperationID
	actorJSON, _ := json.Marshal(req.Actor)
	targetJSON, _ := json.Marshal(target)
	digestBody, _ := json.Marshal([]string{string(principal), string(accepted.OperationID), req.Text, req.Mode})
	sum := sha256.Sum256(digestBody)
	command := seam.LiveControlCommand{CommandID: req.CommandID, ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		Actor: req.Actor, OriginalActor: req.Actor, Target: target, Action: seam.LiveControlSteer, Text: req.Text, State: seam.LiveControlQueued, Digest: hex.EncodeToString(sum[:]), CreatedAt: now, UpdatedAt: now}
	command.Result = &seam.LiveControlResult{State: seam.LiveControlQueued, Target: target, Reason: "conversation_inbox_pending", SteerDelivery: &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, QueuedAt: now}}
	resultJSON, _ := json.Marshal(command.Result)
	_, err = tx.Exec(ctx, `INSERT INTO live_control_commands(command_id,receipt_id,control_operation_id,control_trace_id,principal_id,action,text,request_digest,actor_json,target_json,operation_id,usage_attempt_id,state,created_at,updated_at,result_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, command.CommandID, command.ReceiptID, command.OperationID, command.TraceID, principal, command.Action, command.Text, command.Digest, string(actorJSON), string(targetJSON), target.OperationID, target.UsageAttemptID, command.State, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), string(resultJSON))
	if err != nil {
		return out, err
	}
	if err = appendLiveControlTransition(ctx, tx, command, "", seam.LiveControlQueued, "conversation_inbox_pending", command.Result); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out.Item = seam.InboxItem{ItemID: req.CommandID, ConversationID: accepted.ConversationID, Origin: itemOrigin, SourceRef: source, Content: content, State: "pending", Revision: 1, ArrivalSequence: sequence, CreatedAt: now, Send: &cmd}
	out.Command = command
	s.log.Info("conversation.inbox.control_submitted", "module", "conversation", "conversation_id", accepted.ConversationID, "item_id", req.CommandID, "operation_id", accepted.OperationID, "origin", itemOrigin, "mode", req.Mode, "model_delivery", false)
	return out, nil
}
