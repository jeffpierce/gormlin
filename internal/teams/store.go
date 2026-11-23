package teams

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Store struct {
	homes         *homes.Homes
	conversations *conversation.Store
	log           *slog.Logger

	mu       sync.Mutex
	loaded   bool
	dests    map[destKey]*dest
	msgs     map[string]*msgRec // by message id
	dels     map[string]*msgRec // by delivery id
	channels channelState
	targets  map[string]*DeliveryTarget // delivery id -> captured target, this process only
	replied  map[string]bool            // delivery ids whose reply is already a post in the channel
	chains   map[string]*chain          // channel id -> agent-post chain since the operator's last post, this process only

	lastError string // most recent reconcile failure; shown in diagnostics

	// dirty is set under mu by every section that changes what the Teams view shows; release() pushes it after unlock.
	dirty bool
	sink  atomic.Pointer[sinkBox]
}

func NewStore(l *homes.Homes, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{homes: l, log: log.With("module", "teams"), targets: map[string]*DeliveryTarget{}, replied: map[string]bool{}, chains: map[string]*chain{}}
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

func admissionKey(req MessageRequest) destKey {
	return destKey{kind: req.Channel, target: req.TargetAgentID, channel: req.ChannelID}
}

func validateAdmission(req MessageRequest, recipients []Recipient, channelRevision int64) error {
	switch req.Channel {
	case ChannelAgent:
		if req.TargetAgentID == "" || req.ChannelID != "" {
			return ErrMissingTarget
		}
	case ChannelBroadcast:
		if req.TargetAgentID != "" || req.ChannelID != "" {
			return ErrUnexpectedTarget
		}
	case ChannelTeam:
		if req.TargetAgentID != "" || req.ChannelID == "" || channelRevision < 1 {
			return ErrInvalidChannel
		}
	default:
		return ErrInvalidChannel
	}
	if len(recipients) == 0 {
		return ErrNoRecipients
	}
	if len([]byte(req.Body)) > 8192 {
		return ErrBodyTooLarge
	}
	return nil
}

// AdmitChannelSnapshot revalidates the principal's channel revision and exact
// assigned-member set, appends the message and its deliveries to the
// destination transcript, then queues one wake per available recipient. A wake
// that cannot be queued settles that delivery as failed with the cause; it is
// never retried here.
func (s *Store) AdmitChannelSnapshot(ctx context.Context, req MessageRequest, recipients []Recipient, channelRevision int64, memberIDs []string) (Message, []Delivery, error) {
	if s == nil || s.homes == nil {
		return Message{}, nil, fmt.Errorf("teams: store unavailable")
	}
	if err := validateAdmission(req, recipients, channelRevision); err != nil {
		return Message{}, nil, err
	}
	now := time.Now().UTC()
	message := Message{MessageID: string(seam.NewOpaqueID()), CommandID: req.CommandID, SenderID: req.SenderID,
		Channel: req.Channel, TargetAgentID: req.TargetAgentID, Body: req.Body, CreatedAt: now, State: DeliveryPending, OwnerID: req.OwnerID}
	if message.OwnerID == "" {
		message.OwnerID = req.SenderID
	}
	pending, err := s.admitLocked(&message, req, recipients, channelRevision, memberIDs, now)
	if err != nil {
		s.log.Warn("teams.admit_refused", "channel", req.Channel, "channel_id", req.ChannelID, "cause", err.Error(), "effect", "message not admitted")
		return Message{}, nil, err
	}
	for _, delivery := range pending {
		if wakeErr := s.queueWake(ctx, message, delivery, req.WakeText); wakeErr != nil {
			s.log.Warn("teams.wake_failed", "message_id", message.MessageID, "delivery_id", delivery.DeliveryID, "cause", wakeErr.Error(), "effect", "delivery settled failed; recipient not woken")
			if settleErr := s.Settle(ctx, delivery.DeliveryID, DeliveryReceipt{State: DeliveryFailed, Error: "wake_admission_failed: " + wakeErr.Error()}); settleErr != nil {
				return Message{}, nil, settleErr
			}
			continue
		}
		go s.watchDelivery(PendingDelivery{Message: message, Delivery: delivery})
	}
	return s.LoadByID(ctx, message.MessageID)
}

// admitLocked appends the message and delivery lines and returns the
// deliveries that still need a wake.
func (s *Store) admitLocked(message *Message, req MessageRequest, recipients []Recipient, channelRevision int64, memberIDs []string, now time.Time) ([]Delivery, error) {
	s.mu.Lock()
	defer s.release()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	if req.Channel == ChannelTeam {
		if err := s.validateNamedAdmissionLocked(req, recipients, channelRevision, memberIDs); err != nil {
			return nil, err
		}
		message.ChannelID, message.ChannelRevision = req.ChannelID, channelRevision
	}
	d := s.destLocked(admissionKey(req))
	if err := s.appendLocked(d, transcriptLine{Kind: lineMessage, MessageID: message.MessageID, CommandID: req.CommandID, SenderID: req.SenderID,
		Channel: req.Channel, TargetAgentID: req.TargetAgentID, ChannelID: message.ChannelID, ChannelRevision: message.ChannelRevision, OwnerID: message.OwnerID, Body: req.Body, At: now}); err != nil {
		return nil, err
	}
	var pending []Delivery
	for _, recipient := range recipients {
		delivery := Delivery{DeliveryID: string(seam.NewOpaqueID()), MessageID: message.MessageID, TargetAgentID: recipient.AgentID, State: DeliveryPending, CreatedAt: now}
		line := transcriptLine{Kind: lineDelivery, MessageID: message.MessageID, DeliveryID: delivery.DeliveryID, TargetAgentID: recipient.AgentID, At: now, State: string(DeliveryPending)}
		if recipient.Target != nil && recipient.Target.Valid() && recipient.Target.AdmissionSelectionValid() {
			delivery.ConversationID, delivery.Target = recipient.Target.ConversationID, recipient.Target
			line.ConversationID = delivery.ConversationID
			s.targets[delivery.DeliveryID] = recipient.Target
		} else {
			delivery.State, delivery.Error = DeliveryFailed, recipient.Unavailable
			if delivery.Error == "" {
				delivery.Error = "target coordinate unavailable or incomplete"
			}
			line.State, line.Error = string(DeliveryFailed), delivery.Error
		}
		if err := s.appendLocked(d, line); err != nil {
			return nil, err
		}
		if delivery.State == DeliveryPending {
			pending = append(pending, delivery)
		}
	}
	s.log.Info("teams.admitted", "message_id", message.MessageID, "channel", req.Channel, "channel_id", req.ChannelID, "target_agent_id", req.TargetAgentID,
		"sequence", len(d.messages), "deliveries", len(recipients), "wakes_to_queue", len(pending))
	return pending, nil
}

func (s *Store) LoadByID(ctx context.Context, messageID string) (Message, []Delivery, error) {
	s.mu.Lock()
	if err := s.loadLocked(); err != nil {
		s.mu.Unlock()
		return Message{}, nil, err
	}
	rec, ok := s.msgs[messageID]
	if !ok {
		s.mu.Unlock()
		return Message{}, nil, fmt.Errorf("teams: message %q not found", messageID)
	}
	message, deliveries := *rec.m, make([]Delivery, 0, len(rec.ds))
	for _, item := range rec.ds {
		copied := *item
		copied.Target = s.targets[item.DeliveryID]
		deliveries = append(deliveries, copied)
	}
	s.mu.Unlock()
	if err := s.attachDeliveryReplies(ctx, message, deliveries); err != nil {
		return message, nil, err
	}
	return message, deliveries, nil
}

func (s *Store) List(ctx context.Context, channel ChannelKind, targetAgentID string, before, after, limit int64) (HistoryPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return HistoryPage{}, err
	}
	return s.listHistoryLocked(channel, targetAgentID, "", before, after, limit)
}

func (s *Store) MarkRead(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, sequence int64) error {
	_, err := s.MarkReadBound(ctx, principalID, channel, targetAgentID, sequence, 0)
	return err
}

func (s *Store) Diagnostics(ctx context.Context) (Diagnostics, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return Diagnostics{}, err
	}
	d := Diagnostics{ObservedAt: time.Now().UTC(), MessagesAdmitted: int64(len(s.msgs)), LastError: s.lastError}
	for _, rec := range s.msgs {
		for _, item := range rec.ds {
			switch item.State {
			case DeliveryPending, DeliveryAccepted, DeliveryHeld:
				d.PendingDeliveries++
			case DeliveryInterrupted:
				d.InterruptedDeliveries++
			}
		}
	}
	return d, nil
}
