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
	if err = validateLiveControlActorTx(ctx, nil, req.Actor); err != nil {
		return out, err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, nil, req.Target.OperationID)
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
		_, actorOrigin, e := readAcceptedDispatch(ctx, nil, req.Actor.OperationID)
		if e != nil {
			return out, e
		}
		endpoint = actorOrigin.Endpoint
	}
	if err = requireEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, nil, endpoint, accepted.ConversationID)
	if err != nil {
		return out, err
	}
	out.Owner = seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: accepted.ConversationID}
	child := false
	if req.Actor.Endpoint == nil {
		if child, err = childConversationTx(ctx, nil, accepted.ConversationID, principal); err != nil {
			return out, err
		}
	}

	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, loadErr := f.loadLiveLocked(req.Actor, req.CommandID); loadErr == nil {
		if old.Action != seam.LiveControlSteer || old.Text != req.Text || old.Target.OperationID != req.Target.OperationID {
			return out, admissionConflict("inbox_control_identity_reused", "This control identity already records different input.")
		}
		item := f.inbox[req.CommandID]
		if item == nil {
			return out, admissionProtocol("inbox_control_missing", "The steering input is no longer queued.")
		}
		old.Replayed = true
		out.Command, out.Item = old, item.item
		return out, nil
	} else if !errors.Is(loadErr, sql.ErrNoRows) {
		return out, loadErr
	}
	sequence := f.nextInboxSequence()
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
	item := seam.InboxItem{ItemID: req.CommandID, ConversationID: accepted.ConversationID, Origin: itemOrigin, SourceRef: source, Content: content,
		State: "pending", Revision: 1, ArrivalSequence: sequence, CreatedAt: now, Send: &cmd}
	f.inbox[req.CommandID] = &inboxRecord{item: item, principal: principal}

	// The public control receipt keeps its read/history surface, while the
	// actual pending and delivery state lives in the common inbox.
	target := req.Target
	target.Origin = origin
	out.Interrupt = req.Actor.Endpoint != nil || child
	target.PrincipalID = principal
	target.Conversation = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	target.Binding = accepted.SelectedBinding
	target.OperationID = accepted.OperationID
	digestBody, _ := json.Marshal([]string{string(principal), string(accepted.OperationID), req.Text, req.Mode})
	sum := sha256.Sum256(digestBody)
	command := seam.LiveControlCommand{CommandID: req.CommandID, ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		Actor: req.Actor, OriginalActor: req.Actor, Target: target, Action: seam.LiveControlSteer, Text: req.Text, State: seam.LiveControlQueued, Digest: hex.EncodeToString(sum[:]), CreatedAt: now, UpdatedAt: now}
	command.Result = &seam.LiveControlResult{State: seam.LiveControlQueued, Target: target, Reason: "conversation_inbox_pending", SteerDelivery: &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, QueuedAt: now}}
	rec := &liveRecord{cmd: command, principal: principal}
	rec.addTransition(command, "", seam.LiveControlQueued, "conversation_inbox_pending", command.Result)
	f.live[req.CommandID] = rec
	out.Item, out.Command = item, command
	s.log.Info("conversation.inbox.control_submitted", "module", "conversation", "conversation_id", accepted.ConversationID, "item_id", req.CommandID, "operation_id", accepted.OperationID, "origin", itemOrigin, "mode", req.Mode, "model_delivery", false)
	return out, nil
}
