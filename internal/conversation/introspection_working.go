package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadWorkingTurns returns retained working content for the exact operation
// and conversation supplied by host execution context. Model arguments never
// provide either coordinate.
func (s *Store) ReadWorkingTurns(ctx context.Context, conversationID, operationID seam.OpaqueID) (*seam.WorkingTurnSequence, error) {
	if conversationID == "" || operationID == "" {
		return nil, fmt.Errorf("conversation: working-turn caller coordinates are missing")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, fmt.Errorf("conversation: begin working-turn read: %w", err)
	}
	defer tx.Close()
	var actualConversation, commandRaw string
	if err := tx.QueryRow(ctx, "SELECT conversation_id,command_json FROM dispatch_intents WHERE operation_id=?", string(operationID)).Scan(&actualConversation, &commandRaw); err != nil {
		return nil, fmt.Errorf("conversation: load working-turn operation: %w", err)
	}
	if actualConversation != string(conversationID) {
		return nil, fmt.Errorf("conversation: working-turn operation is outside the calling conversation")
	}
	sequence, err := readWorkingTurnsTx(ctx, tx, string(operationID))
	if err != nil {
		return nil, fmt.Errorf("conversation: read operation working turns: %w", err)
	}
	if sequence != nil {
		return sequence, nil
	}
	var command seam.SendCommand
	if err := json.Unmarshal([]byte(commandRaw), &command); err != nil {
		return nil, fmt.Errorf("conversation: decode accepted working-turn input: %w", err)
	}
	if command.ConversationID != conversationID {
		return nil, fmt.Errorf("conversation: accepted working-turn input is outside the calling conversation")
	}
	return &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: command.Input}}}, nil
}

var _ interface {
	ReadWorkingTurns(context.Context, seam.OpaqueID, seam.OpaqueID) (*seam.WorkingTurnSequence, error)
} = (*Store)(nil)
