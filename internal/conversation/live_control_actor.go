package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateLiveControlActorTx is the current actor authorization witness. It
// deliberately does not qualify the target: a principal may control a
// different accepted operation than the one which supplied the actor proof.
func validateLiveControlActorTx(ctx context.Context, tx *ledger.WriteTx, actor seam.LiveControlActor) error {
	if err := validateLiveControlActor(actor); err != nil {
		return err
	}
	return validateLiveControlActorReadTx(ctx, tx, actor)
}

func validateLiveControlActorReadTx(ctx context.Context, q catalogReader, actor seam.LiveControlActor) error {
	if err := validateLiveControlActor(actor); err != nil {
		return err
	}
	if actor.Endpoint != nil {
		if err := requireEndpointTx(ctx, q, *actor.Endpoint); err != nil {
			return err
		}
		return nil
	}
	accepted, origin, err := readAcceptedDispatch(ctx, q, actor.OperationID)
	if err != nil {
		return err
	}
	actorOrigin := actor.Origin
	actorOrigin.Endpoint = origin.Endpoint
	durablePrincipal := origin.Endpoint.PrincipalID
	if durablePrincipal == "" && origin.Work != nil {
		durablePrincipal = origin.Work.Producer.PrincipalID
	}
	if accepted.OperationID != actor.OperationID || accepted.StandingAgentID != actor.StandingAgentID ||
		accepted.ConfigRevision.String() != actor.ConfigRevision.String() || !reflect.DeepEqual(origin, actorOrigin) {
		return admissionConflict("live_control_actor_provenance", "The AI live-control actor is not the accepted operation provenance.")
	}
	if durablePrincipal == "" || actor.PrincipalID != durablePrincipal {
		return admissionConflict("live_control_actor_principal", "The AI live-control actor principal is not the accepted durable principal.")
	}
	rowsQ, ok := q.(catalogRowsReader)
	if !ok {
		return admissionProtocol("live_control_tool_reader", "The live-control tool evidence reader is unavailable.")
	}
	if err := requireToolStarted(ctx, rowsQ, actor.OperationID, actor.ToolCallID); err != nil {
		return err
	}
	return nil
}

type acceptedDispatch struct {
	Accepted seam.Accepted
	Origin   seam.AcceptedOrigin
	Endpoint seam.SurfaceEndpoint
}

type catalogRowsReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func readAcceptedDispatch(ctx context.Context, q catalogReader, operationID seam.OpaqueID) (seam.Accepted, seam.AcceptedOrigin, error) {
	var out acceptedDispatch
	var acceptedRaw, originRaw string
	var commandID, conversationID, headID seam.OpaqueID
	var generation int
	if err := q.QueryRow(ctx, `SELECT command_id,conversation_id,expected_head_id,expected_generation,accepted_json,origin_json
		FROM dispatch_intents WHERE operation_id=?`, string(operationID)).Scan(&commandID, &conversationID, &headID, &generation, &acceptedRaw, &originRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out.Accepted, out.Origin, admissionProtocol("live_control_operation_missing", "The accepted live-control operation is unavailable.")
		}
		return out.Accepted, out.Origin, err
	}
	if len(acceptedRaw) > maxJournalPayload || len(originRaw) > maxJournalPayload ||
		json.Unmarshal([]byte(acceptedRaw), &out.Accepted) != nil {
		return out.Accepted, out.Origin, admissionProtocol("live_control_acceptance", "The durable live-control acceptance is invalid.")
	}
	if out.Accepted.SchemaVersion != seam.SchemaAccepted || out.Accepted.State != seam.AcceptanceAccepted ||
		out.Accepted.OperationID != operationID || out.Accepted.CommandID != commandID || out.Accepted.ConversationID != conversationID ||
		out.Accepted.ConversationHeadID != headID || out.Accepted.ExpectedConversationGeneration != generation ||
		out.Accepted.ReceiptID == "" || out.Accepted.MessageID == "" {
		return out.Accepted, out.Origin, admissionProtocol("live_control_acceptance", "The durable live-control acceptance is inconsistent.")
	}
	var wrapper struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(originRaw), &wrapper) != nil || wrapper.Origin == nil ||
		wrapper.Origin.ConversationID != conversationID {
		return out.Accepted, out.Origin, admissionProtocol("live_control_origin", "The durable live-control origin is invalid.")
	}
	if wrapper.Origin.Kind != "local-gui" && wrapper.Origin.Kind != "work" {
		return out.Accepted, out.Origin, admissionProtocol("live_control_origin", "The durable live-control origin kind is unsupported.")
	}
	if wrapper.Origin.Kind == "local-gui" && (wrapper.Endpoint.EndpointID == "" || wrapper.Endpoint.Generation <= 0 || wrapper.Endpoint.PrincipalID == "") {
		return out.Accepted, out.Origin, admissionProtocol("live_control_origin", "The durable GUI origin endpoint is invalid.")
	}
	if wrapper.Origin.Kind == "work" && (wrapper.Origin.Work == nil || wrapper.Origin.Work.WorkOriginID == "" || wrapper.Origin.Work.OriginOperationID == "" ||
		wrapper.Origin.Work.InvocationID == "" || wrapper.Origin.Work.Producer.Kind == "" || wrapper.Origin.Work.Producer.ResourceID == "" ||
		wrapper.Origin.Work.Producer.PrincipalID == "" || wrapper.Origin.Work.Producer.StandingAgentID == "" || wrapper.Origin.Work.Producer.ConversationID == "") {
		return out.Accepted, out.Origin, admissionProtocol("live_control_origin", "The durable work origin is incomplete.")
	}
	// AcceptedOrigin.Endpoint is intentionally private on the normal wire
	// shape. The wrapper is its durable source of truth, including zero for
	// accepted work origins that have no GUI endpoint.
	wrapper.Origin.Endpoint = wrapper.Endpoint
	out.Origin, out.Endpoint = *wrapper.Origin, wrapper.Endpoint
	return out.Accepted, out.Origin, nil
}

func requireToolStarted(ctx context.Context, q catalogRowsReader, operationID seam.OpaqueID, toolCallID string) error {
	rows, err := q.Query(ctx, `SELECT payload_json FROM conversation_frames
		WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`, string(operationID), seam.SchemaStreamEvent)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if len(raw) > maxJournalPayload {
			return admissionProtocol("live_control_tool_frame_bounds", "The durable tool frame exceeds its read bound.")
		}
		var event seam.StreamEvent
		if json.Unmarshal(raw, &event) != nil || event.EventType != seam.StreamToolStarted || event.Delta == nil {
			continue
		}
		for _, block := range event.Delta.Blocks {
			if block.ToolCall != nil && string(block.ToolCall.ID) == toolCallID {
				return nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return admissionConflict("live_control_tool_missing", "The AI live-control tool call has no durable tool.started frame.")
}
