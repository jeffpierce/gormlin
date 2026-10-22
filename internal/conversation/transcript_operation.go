package conversation

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachTranscriptOperationIDsTx links only assistant messages to their
// operation in the same read snapshot. A cancelled or failed operation may
// still own a committed assistant message. Multiple operation rows for one
// assistant message are ambiguous and deliberately remain unlinked.
func attachTranscriptOperationIDsTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	rows, err := tx.Query(ctx, `SELECT o.operation_id,o.message_id,o.state,d.accepted_at
		FROM operations o JOIN messages m ON m.message_id=o.message_id AND m.conversation_id=o.conversation_id
		LEFT JOIN dispatch_intents d ON d.operation_id=o.operation_id
		WHERE o.conversation_id=? AND m.role='assistant'`, conversationID)
	if err != nil {
		return err
	}
	defer rows.Close()
	byMessage := make(map[string]string)
	byOutcome := make(map[string]seam.Outcome)
	byAcceptedAt := make(map[string]*time.Time)
	ambiguous := make(map[string]bool)
	for rows.Next() {
		var operationID, messageID, state string
		var acceptedAt sql.NullString
		if err := rows.Scan(&operationID, &messageID, &state, &acceptedAt); err != nil {
			return err
		}
		var accepted *time.Time
		if acceptedAt.Valid {
			parsed, err := time.Parse(time.RFC3339Nano, acceptedAt.String)
			if err != nil {
				return err
			}
			accepted = &parsed
		}
		if previous, ok := byMessage[messageID]; ok && previous != operationID {
			ambiguous[messageID] = true
			delete(byAcceptedAt, messageID)
			continue
		}
		byMessage[messageID] = operationID
		byOutcome[messageID] = seam.Outcome(state)
		byAcceptedAt[messageID] = accepted
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for index := range messages {
		if messages[index].Role != "assistant" || ambiguous[messages[index].MessageID] {
			continue
		}
		messages[index].OperationID = byMessage[messages[index].MessageID]
		messages[index].Outcome = byOutcome[messages[index].MessageID]
		messages[index].AcceptedAt = byAcceptedAt[messages[index].MessageID]
	}
	return nil
}
