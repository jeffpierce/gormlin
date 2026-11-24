package teams

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/filestore"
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
	commands map[string]*msgRec // first retained message by command id
	dels     map[string]*msgRec // by delivery id
	channels channelState
	targets  map[string]*DeliveryTarget // delivery id -> captured target, this process only
	replied  map[string]bool            // delivery ids whose reply is already a post in the channel
	chains   map[string]*chain          // channel id -> agent-post chain since the operator's last post, this process only

	uncertainCommands map[string]error // command IDs with an unresolved admission append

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
	return s.admit(ctx, req, recipients, nil)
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

// resolveNamed runs under the admission lock and uses only prepared context
// and the current channel. Wake admission runs after the lock is released.
type resolveNamed func(*Message, *MessageRequest) ([]Recipient, error)

func (s *Store) admit(ctx context.Context, req MessageRequest, recipients []Recipient, resolve resolveNamed) (Message, []Delivery, error) {
	if s == nil || s.homes == nil {
		return Message{}, nil, fmt.Errorf("teams: store unavailable")
	}
	now := time.Now().UTC()
	message := Message{MessageID: string(seam.NewOpaqueID()), CommandID: req.CommandID, SenderID: req.SenderID,
		Channel: req.Channel, TargetAgentID: req.TargetAgentID, Body: req.Body, CreatedAt: now, State: DeliveryPending, OwnerID: req.OwnerID}
	if message.OwnerID == "" {
		message.OwnerID = req.SenderID
	}
	pending, err := s.admitLocked(&message, &req, recipients, resolve, now)
	if err != nil {
		s.log.Warn("teams.admit_refused", "command_id", req.CommandID, "channel", req.Channel, "channel_id", req.ChannelID, "cause", err.Error())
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

// admitLocked commits the message and all initial deliveries before returning
// the wakes owned by this call.
func (s *Store) admitLocked(message *Message, req *MessageRequest, recipients []Recipient, resolve resolveNamed, now time.Time) ([]Delivery, error) {
	s.mu.Lock()
	defer s.release()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	if rec, err := s.findCommandLocked(*req); err != nil {
		return nil, err
	} else if rec != nil {
		*message = *rec.m
		s.logCommandReplay(rec.m)
		return nil, nil
	}
	if resolve != nil {
		var err error
		recipients, err = resolve(message, req)
		if err != nil {
			return nil, err
		}
	}
	if err := validateAdmission(*req, recipients, message.ChannelRevision); err != nil {
		return nil, err
	}
	d := s.destLocked(admissionKey(*req))
	rows := make([]transcriptLine, 1, len(recipients)+1)
	rows[0] = transcriptLine{Kind: lineMessage, MessageID: message.MessageID, CommandID: req.CommandID, SenderID: req.SenderID,
		Channel: req.Channel, TargetAgentID: req.TargetAgentID, ChannelID: message.ChannelID, ChannelRevision: message.ChannelRevision, OwnerID: message.OwnerID, Body: req.Body, At: now,
		RouteSelection: retainedSelection(req.RouteModel), InitialDeliveryCount: len(recipients)}
	var pending []Delivery
	for _, recipient := range recipients {
		delivery := Delivery{DeliveryID: string(seam.NewOpaqueID()), MessageID: message.MessageID, TargetAgentID: recipient.AgentID, State: DeliveryPending, CreatedAt: now}
		if recipient.Target != nil && recipient.Target.Valid() && recipient.Target.AdmissionSelectionValid() {
			delivery.ConversationID, delivery.Target = recipient.Target.ConversationID, recipient.Target
		} else {
			delivery.State, delivery.Error = DeliveryFailed, recipient.Unavailable
			if delivery.Error == "" {
				delivery.Error = "target coordinate unavailable or incomplete"
			}
		}
		rows = append(rows, transcriptLine{Kind: lineDelivery, MessageID: message.MessageID, At: now,
			DeliveryID: delivery.DeliveryID, TargetAgentID: delivery.TargetAgentID, ConversationID: delivery.ConversationID,
			State: string(delivery.State), Error: delivery.Error})
		if delivery.State == DeliveryPending {
			pending = append(pending, delivery)
		}
	}
	if err := s.commitAdmissionLocked(d, rows, func(rel string, rows []transcriptLine) (bool, error) {
		return filestore.AppendJSONLBatch(s.homes.Files, rel, rows)
	}); err != nil {
		return nil, err
	}
	for _, delivery := range pending {
		s.targets[delivery.DeliveryID] = delivery.Target
	}
	if req.Channel == ChannelTeam && req.RouteModel != nil {
		s.startChainLocked(req.ChannelID, *req.RouteModel)
	}
	s.log.Info("teams.admitted", "message_id", message.MessageID, "command_id", req.CommandID, "channel", req.Channel, "channel_id", req.ChannelID,
		"channel_revision", message.ChannelRevision, "target_agent_id", req.TargetAgentID,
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
