package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Store struct {
	ledger        *ledger.Ledger
	conversations *conversation.Store
	log           *slog.Logger
}

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log}
}

// SetConversationStore installs the common work authority before the Teams
// host is shared. Delivery producers retain this store after endpoint expiry.
func (s *Store) SetConversationStore(conversations *conversation.Store) {
	if s != nil && s.conversations == nil {
		s.conversations = conversations
	}
}

type Recipient struct {
	AgentID     string
	Target      *DeliveryTarget
	Unavailable string
}

func (s *Store) Admit(ctx context.Context, req MessageRequest, recipients []Recipient) (Message, []Delivery, error) {
	return s.AdmitChannelSnapshot(ctx, req, recipients, 0, nil)
}

// AdmitChannelSnapshot revalidates the principal's channel revision and exact
// assigned-member set in the same transaction that persists the message and
// every delivery. The older Admit API remains the Broadcast/agent wrapper.
func (s *Store) AdmitChannelSnapshot(ctx context.Context, req MessageRequest, recipients []Recipient, channelRevision int64, memberIDs []string) (Message, []Delivery, error) {
	if s == nil || s.ledger == nil {
		return Message{}, nil, fmt.Errorf("teams: store unavailable")
	}
	switch req.Channel {
	case ChannelAgent:
		if req.TargetAgentID == "" || req.ChannelID != "" {
			return Message{}, nil, ErrMissingTarget
		}
	case ChannelBroadcast:
		if req.TargetAgentID != "" || req.ChannelID != "" {
			return Message{}, nil, ErrUnexpectedTarget
		}
	case ChannelTeam:
		if req.TargetAgentID != "" || req.ChannelID == "" || channelRevision < 1 {
			return Message{}, nil, ErrInvalidChannel
		}
	default:
		return Message{}, nil, ErrInvalidChannel
	}
	if len(recipients) == 0 {
		return Message{}, nil, ErrNoRecipients
	}
	if len([]byte(req.Body)) > 8192 {
		return Message{}, nil, ErrBodyTooLarge
	}
	now := time.Now().UTC()
	message := Message{MessageID: string(seam.NewOpaqueID()), CommandID: req.CommandID, SenderID: req.SenderID,
		Channel: req.Channel, TargetAgentID: req.TargetAgentID, Body: req.Body, CreatedAt: now, State: DeliveryPending}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return Message{}, nil, err
	}
	defer tx.Rollback()
	if req.CommandID != "" {
		var existing, sender, channel, target, channelID, body string
		if err := tx.QueryRow(ctx, `SELECT message_id,sender_id,channel_kind,COALESCE(target_agent_id,''),COALESCE(channel_id,''),body FROM teams_messages WHERE command_id=?`, req.CommandID).Scan(&existing, &sender, &channel, &target, &channelID, &body); err == nil {
			if sender != req.SenderID || ChannelKind(channel) != req.Channel || target != req.TargetAgentID || channelID != req.ChannelID || body != req.Body {
				return Message{}, nil, ErrCommandConflict
			}
			if err := tx.Rollback(); err != nil {
				return Message{}, nil, err
			}
			retained, deliveries, err := s.LoadByID(ctx, existing)
			if err != nil {
				return Message{}, nil, err
			}
			if !matchesRetainedRoute(req.RouteModel, deliveries) {
				return Message{}, nil, ErrCommandConflict
			}
			return retained, deliveries, nil
		} else if err != sql.ErrNoRows {
			return Message{}, nil, err
		}
	}
	if req.Channel == ChannelTeam {
		if err := validateNamedAdmission(ctx, tx, req, recipients, channelRevision, memberIDs); err != nil {
			return Message{}, nil, err
		}
		message.ChannelID, message.ChannelRevision = req.ChannelID, channelRevision
	}
	if _, err := tx.Exec(ctx, `INSERT INTO teams_messages(message_id,command_id,sender_id,channel_kind,target_agent_id,channel_id,channel_revision,body,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		message.MessageID, message.CommandID, message.SenderID, message.Channel, nullable(req.TargetAgentID), nullable(req.ChannelID), message.ChannelRevision, message.Body, message.State, now.Format(time.RFC3339Nano)); err != nil {
		return Message{}, nil, err
	}
	if err := insertActivityTx(ctx, tx, message, nil, "admitted", now); err != nil {
		return Message{}, nil, err
	}
	deliveries := make([]Delivery, 0, len(recipients))
	for _, recipient := range recipients {
		delivery := Delivery{DeliveryID: string(seam.NewOpaqueID()), MessageID: message.MessageID, TargetAgentID: recipient.AgentID,
			State: DeliveryPending, CreatedAt: now}
		var targetJSON string
		if recipient.Target != nil && recipient.Target.Valid() && recipient.Target.AdmissionSelectionValid() {
			delivery.ConversationID = recipient.Target.ConversationID
			delivery.Target = recipient.Target
			encoded, encodeErr := json.Marshal(recipient.Target)
			if encodeErr != nil {
				return Message{}, nil, encodeErr
			}
			targetJSON = string(encoded)
		} else {
			delivery.State = DeliveryFailed
			delivery.Error = recipient.Unavailable
			if delivery.Error == "" {
				delivery.Error = "target coordinate unavailable or incomplete"
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO teams_deliveries(delivery_id,message_id,target_agent_id,conversation_id,target_json,state,error,created_at) VALUES(?,?,?,?,?,?,?,?)`,
			delivery.DeliveryID, delivery.MessageID, delivery.TargetAgentID, nullable(delivery.ConversationID), nullable(targetJSON), delivery.State, nullable(delivery.Error), now.Format(time.RFC3339Nano)); err != nil {
			return Message{}, nil, err
		}
		if delivery.State == DeliveryFailed {
			if err := insertActivityTx(ctx, tx, message, &delivery, activityKind(delivery.State), now); err != nil {
				return Message{}, nil, err
			}
		}
		if delivery.State == DeliveryPending {
			origin, admitErr := s.admitDeliveryWakeTx(ctx, tx, message, delivery)
			if admitErr != nil {
				return Message{}, nil, admitErr
			}
			if err := s.linkDeliveryWakeTx(ctx, tx, delivery.DeliveryID, origin); err != nil {
				return Message{}, nil, err
			}
			delivery.WorkOriginID = string(origin.WorkOriginID)
			delivery.ProducerRevision = origin.ProducerRevision
		}
		deliveries = append(deliveries, delivery)
	}
	if err := refreshMessageState(ctx, tx, message.MessageID); err != nil {
		return Message{}, nil, err
	}
	if err := tx.Commit(); err != nil {
		return Message{}, nil, err
	}
	message, deliveries, err = s.LoadByID(ctx, message.MessageID)
	return message, deliveries, err
}

func (s *Store) LoadByID(ctx context.Context, messageID string) (Message, []Delivery, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Message{}, nil, err
	}
	defer tx.Close()
	message, err := scanMessage(tx.QueryRow(ctx, `SELECT sequence,message_id,command_id,sender_id,channel_kind,COALESCE(target_agent_id,''),COALESCE(channel_id,''),channel_revision,body,state,created_at FROM teams_messages WHERE message_id=?`, messageID))
	if err != nil {
		return Message{}, nil, err
	}
	deliveries, err := scanDeliveries(ctx, tx, messageID)
	if err != nil {
		return message, nil, err
	}
	if err = s.attachDeliveryReplies(ctx, deliveries); err != nil {
		return message, nil, err
	}
	return message, deliveries, nil
}

func (s *Store) List(ctx context.Context, channel ChannelKind, targetAgentID string, before, after, limit int64) (HistoryPage, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return HistoryPage{}, err
	}
	defer tx.Close()
	return listHistoryTx(ctx, tx, channel, targetAgentID, "", before, after, limit)
}

func (s *Store) MarkRead(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, sequence int64) error {
	_, err := s.MarkReadBound(ctx, principalID, channel, targetAgentID, sequence, 0)
	return err
}

func (s *Store) Diagnostics(ctx context.Context) (Diagnostics, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Diagnostics{}, err
	}
	defer tx.Close()
	var d Diagnostics
	d.ObservedAt = time.Now().UTC()
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM teams_messages`).Scan(&d.MessagesAdmitted); err != nil {
		return Diagnostics{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM teams_deliveries WHERE state='pending' OR state='accepted'`).Scan(&d.PendingDeliveries); err != nil {
		return Diagnostics{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM teams_deliveries WHERE state='uncertain'`).Scan(&d.UncertainDeliveries); err != nil {
		return Diagnostics{}, err
	}
	return d, nil
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

type rowScanner interface{ Scan(...any) error }

func scanMessage(row rowScanner) (Message, error) {
	var m Message
	var channel, state, created string
	if err := row.Scan(&m.Sequence, &m.MessageID, &m.CommandID, &m.SenderID, &channel, &m.TargetAgentID, &m.ChannelID, &m.ChannelRevision, &m.Body, &state, &created); err != nil {
		return Message{}, err
	}
	m.Channel = ChannelKind(channel)
	m.State = DeliveryState(state)
	m.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return m, nil
}
