package teams

import (
	"fmt"
	"strings"
	"time"
)

// The lines of a Teams destination transcript (transcripts/teams-*.jsonl).
// A message is one line; a delivery's outcome and a principal's read position
// are later lines about it, and the last line for the same subject wins. The
// message sequence is the message's position among message lines, so it is the
// same after every restart.
const (
	lineMessage  = "teams.message"
	lineDelivery = "teams.delivery"
	lineRead     = "teams.read"
)

type transcriptLine struct {
	Kind string `json:"kind"`

	MessageID       string      `json:"message_id,omitempty"`
	CommandID       string      `json:"command_id,omitempty"`
	SenderID        string      `json:"sender_id,omitempty"`
	Channel         ChannelKind `json:"channel,omitempty"`
	TargetAgentID   string      `json:"target_agent_id,omitempty"`
	ChannelID       string      `json:"channel_id,omitempty"`
	ChannelRevision int64       `json:"channel_revision,omitempty"`
	OwnerID         string      `json:"owner_id,omitempty"`
	Body            string      `json:"body,omitempty"`
	At              time.Time   `json:"at,omitempty"`

	DeliveryID     string `json:"delivery_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	State          string `json:"state,omitempty"`
	Error          string `json:"error,omitempty"`

	PrincipalID      string `json:"principal_id,omitempty"`
	Sequence         int64  `json:"sequence,omitempty"`
	ActivitySequence int64  `json:"activity_sequence,omitempty"`
}

func terminal(state DeliveryState) bool {
	return state == DeliveryCompleted || state == DeliveryFailed || state == DeliveryInterrupted || state == DeliveryHeld
}

// apply folds one line into memory. Both a live append and the replay of a
// transcript at start go through it, so the two cannot disagree.
func (s *Store) apply(d *dest, l transcriptLine) error {
	switch l.Kind {
	case lineMessage:
		m := &Message{Sequence: int64(len(d.messages) + 1), MessageID: l.MessageID, CommandID: l.CommandID, SenderID: l.SenderID,
			Channel: l.Channel, TargetAgentID: l.TargetAgentID, ChannelID: l.ChannelID, ChannelRevision: l.ChannelRevision,
			Body: l.Body, CreatedAt: l.At, State: DeliveryPending, OwnerID: l.OwnerID}
		if m.OwnerID == "" {
			m.OwnerID = m.SenderID
		}
		if strings.HasPrefix(m.CommandID, replyCommandPrefix) {
			s.replied[strings.TrimPrefix(m.CommandID, replyCommandPrefix)] = true
		}
		d.messages = append(d.messages, m)
		s.msgs[m.MessageID] = &msgRec{m: m, dest: d}
		d.activity = append(d.activity, activityRec{seq: int64(len(d.activity) + 1), messageID: m.MessageID, kind: "admitted"})
	case lineDelivery:
		rec, ok := s.msgs[l.MessageID]
		if !ok {
			return fmt.Errorf("teams: delivery line names unknown message %q", l.MessageID)
		}
		state := DeliveryState(l.State)
		var existing *Delivery
		for _, item := range rec.ds {
			if item.DeliveryID == l.DeliveryID {
				existing = item
			}
		}
		if existing == nil {
			existing = &Delivery{DeliveryID: l.DeliveryID, MessageID: l.MessageID, TargetAgentID: l.TargetAgentID, CreatedAt: l.At}
			rec.ds = append(rec.ds, existing)
			s.dels[l.DeliveryID] = rec
		}
		existing.ConversationID, existing.State, existing.Error = l.ConversationID, state, l.Error
		if terminal(state) {
			at := l.At
			existing.SettledAt = &at
			d.activity = append(d.activity, activityRec{seq: int64(len(d.activity) + 1), messageID: l.MessageID, deliveryID: l.DeliveryID, kind: string(state)})
		}
		refreshMessageState(rec)
	case lineRead:
		cur := d.reads[l.PrincipalID]
		cur.seq, cur.activitySeq = max(cur.seq, l.Sequence), max(cur.activitySeq, l.ActivitySequence)
		d.reads[l.PrincipalID] = cur
	default:
		return fmt.Errorf("teams: unknown transcript line kind %q", l.Kind)
	}
	return nil
}

// refreshMessageState derives a message's state from its deliveries.
func refreshMessageState(rec *msgRec) {
	var pending, interrupted, held, failed int
	for _, item := range rec.ds {
		switch item.State {
		case DeliveryPending, DeliveryAccepted:
			pending++
		case DeliveryInterrupted:
			interrupted++
		case DeliveryHeld:
			held++
		case DeliveryFailed:
			failed++
		}
	}
	state := DeliveryCompleted
	switch {
	case len(rec.ds) == 0 && recordOnly(rec.m):
		state = DeliveryCompleted
	case len(rec.ds) == 0:
		state = DeliveryPending
	case pending > 0:
		state = DeliveryPending
	case interrupted > 0:
		state = DeliveryInterrupted
	case held > 0:
		state = DeliveryHeld
	case failed == len(rec.ds):
		state = DeliveryFailed
	case failed > 0:
		state = DeliveryPartial
	}
	rec.m.State = state
}
