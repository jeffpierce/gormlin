package teams

import (
	"context"
	"database/sql"
	"fmt"
)

// LoadByCommandID is the replay gate. Callers use it before reading a fresh
// directory so an acknowledged command is answered from its durable result,
// even if the live configuration has since changed.
func (s *Store) LoadByCommandID(ctx context.Context, commandID string) (Message, []Delivery, bool, error) {
	if s == nil || s.ledger == nil {
		return Message{}, nil, false, fmt.Errorf("teams: store unavailable")
	}
	if commandID == "" {
		return Message{}, nil, false, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Message{}, nil, false, err
	}
	defer tx.Close()
	var messageID string
	err = tx.QueryRow(ctx, `SELECT message_id FROM teams_messages WHERE command_id=?`, commandID).Scan(&messageID)
	if err == sql.ErrNoRows {
		return Message{}, nil, false, nil
	}
	if err != nil {
		return Message{}, nil, false, err
	}
	message, deliveries, err := s.LoadByID(ctx, messageID)
	return message, deliveries, true, err
}
