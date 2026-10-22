package review

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyCurrentReviewExecutionTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, target seam.DAGWorkerTarget) error {
	if id.OperationID == "" || id.ToolCallID == "" || id.StandingAgentID != target.StandingAgentID ||
		id.ConfigRevision.IsZero() || id.Origin.Endpoint.PrincipalID != target.PrincipalID ||
		id.Origin.ConversationID != target.Child.ConversationID {
		return errors.New("review: current execution identity is incomplete")
	}
	var acceptedJSON, originJSON string
	err := tx.QueryRow(ctx, `SELECT accepted_json,origin_json FROM dispatch_intents WHERE operation_id=?`, string(id.OperationID)).Scan(&acceptedJSON, &originJSON)
	if err != nil {
		return err
	}
	var accepted seam.Accepted
	var saved struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(acceptedJSON), &accepted) != nil || json.Unmarshal([]byte(originJSON), &saved) != nil || saved.Origin == nil {
		return errors.New("review: current execution receipt is invalid")
	}
	providedOrigin, savedOrigin := id.Origin, *saved.Origin
	providedEndpoint := providedOrigin.Endpoint
	providedOrigin.Endpoint, savedOrigin.Endpoint = seam.SurfaceEndpoint{}, seam.SurfaceEndpoint{}
	if !reflect.DeepEqual(providedOrigin, savedOrigin) || saved.Endpoint.PrincipalID != target.PrincipalID ||
		(providedEndpoint.EndpointID != "" && providedEndpoint != saved.Endpoint) ||
		(providedEndpoint.PrincipalID != "" && providedEndpoint.PrincipalID != saved.Endpoint.PrincipalID) {
		return errors.New("review: current execution origin differs from its accepted receipt")
	}
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted ||
		accepted.ConversationID != target.Child.ConversationID || accepted.StandingAgentID != target.StandingAgentID ||
		accepted.ConfigRevision.String() != id.ConfigRevision.String() {
		return errors.New("review: current execution acceptance differs from its host identity")
	}
	rows, err := tx.Query(ctx, `SELECT payload_json FROM conversation_frames WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`,
		string(id.OperationID), seam.SchemaStreamEvent)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var event seam.StreamEvent
		if json.Unmarshal(raw, &event) != nil || event.EventType != seam.StreamToolStarted || event.Delta == nil {
			continue
		}
		for _, block := range event.Delta.Blocks {
			if block.ToolCall != nil && string(block.ToolCall.ID) == id.ToolCallID {
				return nil
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return errors.New("review: current tool call has no durable tool.started frame")
}
