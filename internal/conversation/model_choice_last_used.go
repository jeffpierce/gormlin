package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func lastUsedRouteModelTx(ctx context.Context, tx *ledger.ReadTx, principalID seam.OpaqueID, log *slog.Logger) (*seam.RouteModelIntent, error) {
	beforeAt, beforeOperation := "9999-12-31T23:59:59.999999999Z", "~"
	for {
		rows, err := tx.Query(ctx, `SELECT f.conversation_sequence,f.conversation_id,d.operation_id,d.accepted_at,
			CASE WHEN length(CAST(f.payload_json AS BLOB))<=? THEN f.payload_json ELSE '' END
			FROM conversation_frames f JOIN dispatch_intents d ON d.operation_id=f.operation_id
			WHERE json_extract(d.origin_json,'$.origin.kind')='local-gui'
			AND json_extract(d.origin_json,'$.endpoint.principal_id')=?
			AND (d.accepted_at<? OR (d.accepted_at=? AND d.operation_id<?))
			AND f.schema_version=? AND f.event_key='accepted' ORDER BY d.accepted_at DESC,d.operation_id DESC LIMIT 500`,
			maxJournalPayload, principalID, beforeAt, beforeAt, beforeOperation, seam.SchemaAccepted)
		if err != nil {
			return nil, err
		}
		count := 0
		for rows.Next() {
			count++
			var sequence int64
			var frameConversation, operation seam.OpaqueID
			var acceptedAt, payload string
			if err := rows.Scan(&sequence, &frameConversation, &operation, &acceptedAt, &payload); err != nil {
				_ = rows.Close()
				return nil, err
			}
			beforeAt, beforeOperation = acceptedAt, string(operation)
			var accepted struct {
				SchemaVersion  string                     `json:"schema_version"`
				ConversationID seam.OpaqueID              `json:"conversation_id"`
				OperationID    seam.OpaqueID              `json:"operation_id"`
				State          seam.AcceptanceState       `json:"state"`
				RouteModel     *seam.RouteModelCoordinate `json:"selected_route_model"`
			}
			if json.Unmarshal([]byte(payload), &accepted) != nil || accepted.SchemaVersion != seam.SchemaAccepted ||
				accepted.ConversationID != frameConversation || accepted.OperationID != operation || accepted.State != seam.AcceptanceAccepted {
				log.Debug("conversation.model_choice.frame_skipped", "module", "conversation", "sequence", sequence, "reason", "malformed_or_incomplete_acceptance")
				continue
			}
			if accepted.RouteModel != nil && accepted.RouteModel.RouteModelIntent.Complete() {
				choice := accepted.RouteModel.RouteModelIntent
				_ = rows.Close()
				return &choice, nil
			}
			log.Debug("conversation.model_choice.frame_skipped", "module", "conversation", "sequence", sequence, "reason", "binding_only_or_incomplete_route_model")
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if count < 500 {
			return nil, nil
		}
	}
}
