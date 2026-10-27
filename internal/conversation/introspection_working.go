package conversation

import (
	"context"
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
	facts, err := readDispatchFacts(ctx, operationID)
	if err != nil {
		return nil, fmt.Errorf("conversation: load working-turn operation: %w", err)
	}
	if !facts.Found || facts.ConversationID != conversationID {
		return nil, fmt.Errorf("conversation: working-turn operation is outside the calling conversation")
	}
	sequence, err := readWorkingTurnsTx(ctx, nil, string(operationID))
	if err != nil {
		return nil, fmt.Errorf("conversation: read operation working turns: %w", err)
	}
	if sequence != nil {
		return sequence, nil
	}
	if facts.Command == nil || facts.Command.ConversationID != conversationID {
		return nil, fmt.Errorf("conversation: accepted working-turn input is outside the calling conversation")
	}
	command := *facts.Command
	return &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: command.Input}}}, nil
}

var _ interface {
	ReadWorkingTurns(context.Context, seam.OpaqueID, seam.OpaqueID) (*seam.WorkingTurnSequence, error)
} = (*Store)(nil)
