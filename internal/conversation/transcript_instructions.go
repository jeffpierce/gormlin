package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Display only the exact committed operation's accepted definition provenance.
// This does not reread current config or materialize Palace instruction bodies.
func attachTranscriptInstructionsTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	ids := make([]string, 0, len(messages)/2)
	for _, message := range messages {
		if message.Role == "assistant" {
			ids = append(ids, message.MessageID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	in, args := sqlIn(ids)
	args = append([]any{conversationID}, args...)
	rows, err := tx.Query(ctx, `SELECT h.generation,o.operation_id,r.receipt_id,r.receipt_json,c.standing_agent_id
		FROM conversation_heads h
		JOIN conversations c ON c.conversation_id=h.conversation_id
		JOIN operations o ON o.message_id=h.message_id AND o.conversation_id=h.conversation_id
		JOIN receipts r ON r.operation_id=o.operation_id
		WHERE h.conversation_id=? AND h.message_id IN (`+in+`) AND o.state='completed' AND r.outcome='completed'`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[int64]int{}
	definitions := map[int64]*seam.AcceptedAgentDefinition{}
	for rows.Next() {
		var generation int64
		var operationID, receiptID, raw, agentID string
		if err := rows.Scan(&generation, &operationID, &receiptID, &raw, &agentID); err != nil {
			return err
		}
		counts[generation]++
		var receipt seam.Receipt
		if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.OperationID != seam.OpaqueID(operationID) || receipt.ReceiptID != seam.OpaqueID(receiptID) || receipt.Causal.ConversationID != seam.OpaqueID(conversationID) || receipt.Outcome != seam.OutcomeCompleted {
			continue
		}
		definition := receipt.AgentDefinition
		if definition == nil || definition.StandingAgentID != seam.OpaqueID(agentID) || definition.Revision == 0 || definition.Digest == "" {
			continue
		}
		definitions[generation] = definition
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range messages {
		if counts[messages[i].Generation] == 1 {
			messages[i].AgentDefinition = definitions[messages[i].Generation]
		}
	}
	return nil
}
