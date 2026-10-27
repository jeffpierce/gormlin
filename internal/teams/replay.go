package teams

import (
	"context"
	"fmt"
)

// LoadByCommandID used to be the idempotency gate. Commands carry no durable
// identity any more: a repeated command is a new message. It reports "not
// found" so Authority.Send always admits.
func (s *Store) LoadByCommandID(ctx context.Context, commandID string) (Message, []Delivery, bool, error) {
	if s == nil || s.ledger == nil {
		return Message{}, nil, false, fmt.Errorf("teams: store unavailable")
	}
	return Message{}, nil, false, nil
}
