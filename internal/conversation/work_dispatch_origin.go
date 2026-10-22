package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"reflect"
)

type dispatchOrigin struct {
	kind        string
	operationID seam.OpaqueID
	target      seam.ConversationCoordinate
	binding     seam.WorkBindingIntent
	routeModel  *seam.RouteModelCoordinate
	input       seam.Content
}

func (w *WorkDispatch) loadOrigin(ctx context.Context, q catalogReader) (out dispatchOrigin, err error) {
	return loadOriginForIdentityTx(ctx, q, w.producer.identity, w.command.WorkOriginID)
}

func loadOriginForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, originID seam.OpaqueID) (out dispatchOrigin, err error) {
	key, err := producerKey(identity)
	if err != nil {
		return out, err
	}
	var raw, receipt, digest, commandID, receiptID string
	var childID, childAgent, childHead sql.NullString
	var childGeneration sql.NullInt64
	var destination seam.ConversationCoordinate
	err = q.QueryRow(ctx, `SELECT origin_kind,operation_id,accepted_command_json,result_json,request_digest,command_id,receipt_id,
 destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
 child_conversation_id,child_standing_agent_id,child_head_id,child_generation
		 FROM work_origins WHERE work_origin_id=? AND producer_key=?`, originID, key).Scan(&out.kind, &out.operationID, &raw, &receipt, &digest, &commandID, &receiptID,
		&destination.ConversationID, &destination.StandingAgentID, &destination.HeadID, &destination.Generation, &childID, &childAgent, &childHead, &childGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("work_origin_missing")
	}
	if err != nil {
		return out, err
	}
	if len(raw) > seam.MaxWorkCommandBytes || len(receipt) > seam.MaxWorkCommandBytes {
		return out, admissionProtocol("origin_bounds", "The saved work origin exceeds its read bound.")
	}
	corrupt := func() (dispatchOrigin, error) {
		return dispatchOrigin{}, admissionProtocol("origin_corrupt", "The saved work origin command and receipt disagree.")
	}
	switch out.kind {
	case "child":
		var c canonicalChildCommand
		var r seam.ChildAdmission
		if json.Unmarshal([]byte(raw), &c) != nil || json.Unmarshal([]byte(receipt), &r) != nil {
			return corrupt()
		}
		cmd, body, actual, e := canonicalizeChildCommand(c.toCommand())
		if e != nil || string(body) != raw || actual != digest || r.RequestDigest != digest || r.SchemaVersion != seam.ChildAdmissionSchema ||
			r.WorkOriginID != originID || r.Producer != identity || r.CommandID != cmd.CommandID || string(r.CommandID) != commandID ||
			r.OperationID != out.operationID || string(r.ReceiptID) != receiptID || r.ProducerRevision != cmd.ProducerRevision ||
			r.Source != cmd.Source || r.Destination != cmd.Destination || r.Destination != destination || r.Binding != cmd.Binding || !sameRouteModelIdentity(r.RouteModel, cmd.RouteModel) || r.ConfigRevision != cmd.ExpectedConfigRevision ||
			!childID.Valid || !childAgent.Valid || !childHead.Valid || !childGeneration.Valid ||
			string(r.Child.ConversationID) != childID.String || string(r.Child.StandingAgentID) != childAgent.String || string(r.Child.HeadID) != childHead.String || int64(r.Child.Generation) != childGeneration.Int64 {
			return corrupt()
		}
		out.target, out.binding, out.routeModel, out.input = r.Child, cmd.Binding, cmd.RouteModel, cmd.Input
	case "wake":
		var c canonicalWakeCommand
		var r seam.WakeAdmission
		if json.Unmarshal([]byte(raw), &c) != nil || json.Unmarshal([]byte(receipt), &r) != nil || c.Action != wakeActionDiscriminator {
			return corrupt()
		}
		cmd := c.WakeCreateCommand
		if c.OriginalAttachment != nil {
			a := c.OriginalAttachment
			cmd.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
		}
		cmd, body, actual, e := canonicalizeWakeCommand(cmd)
		if e != nil || string(body) != raw || actual != digest || r.RequestDigest != digest || r.SchemaVersion != seam.WakeAdmissionSchema ||
			r.WorkOriginID != originID || r.Producer != identity || r.CommandID != cmd.CommandID || string(r.CommandID) != commandID ||
			r.OperationID != out.operationID || string(r.ReceiptID) != receiptID || r.ProducerRevision != cmd.ProducerRevision ||
			r.Source != cmd.Source || r.Destination != cmd.Destination || r.Destination != destination || r.Binding != cmd.Binding ||
			!sameRouteModelIdentity(r.RouteModel, cmd.RouteModel) || r.ConfigRevision != cmd.ExpectedConfigRevision {
			return corrupt()
		}
		out.target, out.binding, out.routeModel, out.input = r.Destination, cmd.Binding, cmd.RouteModel, cmd.Input
	default:
		return corrupt()
	}
	if out.operationID == "" || out.target.ConversationID == "" || out.target.StandingAgentID == "" {
		return corrupt()
	}
	return out, nil
}
func (w *WorkDispatch) replay(ctx context.Context, q catalogReader) (*seam.Accepted, error) {
	key, err := producerKey(w.producer.identity)
	if err != nil {
		return nil, err
	}
	var stored workInvocationStored
	if w.command.Sequence > 1 {
		stored, err = readLatestWorkInvocationTx(ctx, q, key, w.command.WorkOriginID, w.store.transcriptFiles)
	} else {
		stored, err = readWorkInvocationTx(ctx, q, key, w.command.WorkOriginID)
	}
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "work_invocation_missing" {
			return nil, nil
		}
		return nil, err
	}
	if w.command.Sequence > 1 && stored.Invocation.Sequence+1 == w.command.Sequence {
		// The prior invocation is the exact predecessor; this plan is the next
		// not-yet-admitted successor, not a replay of the original dispatch.
		return nil, nil
	}
	if stored.Invocation.RequestDigest != w.digest || !reflect.DeepEqual(stored.Invocation.Command, w.command) {
		return nil, admissionConflict("work_dispatch_changed", "This work origin already has a different dispatch request.")
	}
	w.store.log.Info("conversation.work.dispatch_replayed", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "invocation_id", stored.Invocation.InvocationID, "operation_id", stored.Invocation.Accepted.OperationID, "outcome", "replayed")
	return &stored.Invocation.Accepted, nil
}
