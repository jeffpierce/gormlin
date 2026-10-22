package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func scanDeliveries(ctx context.Context, tx *ledger.ReadTx, messageID string) ([]Delivery, error) {
	rows, err := tx.Query(ctx, `SELECT delivery_id,message_id,target_agent_id,COALESCE(conversation_id,''),COALESCE(target_json,''),COALESCE(work_origin_id,''),COALESCE(enrollment_sequence,0),COALESCE(producer_revision,0),COALESCE(operation_id,''),COALESCE(receipt_id,''),state,COALESCE(error,''),created_at,settled_at FROM teams_deliveries WHERE message_id=? ORDER BY created_at,delivery_id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var state, created, targetJSON string
		var settled sql.NullString
		if err := rows.Scan(&d.DeliveryID, &d.MessageID, &d.TargetAgentID, &d.ConversationID, &targetJSON, &d.WorkOriginID, &d.EnrollmentSequence, &d.ProducerRevision, &d.OperationID, &d.ReceiptID, &state, &d.Error, &created, &settled); err != nil {
			return nil, err
		}
		d.State = DeliveryState(state)
		if targetJSON != "" {
			var target DeliveryTarget
			if err := json.Unmarshal([]byte(targetJSON), &target); err != nil {
				return nil, fmt.Errorf("teams: decode delivery target %s: %w", d.DeliveryID, err)
			}
			d.Target = &target
		}
		d.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		if settled.Valid {
			value, _ := time.Parse(time.RFC3339Nano, settled.String)
			d.SettledAt = &value
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
