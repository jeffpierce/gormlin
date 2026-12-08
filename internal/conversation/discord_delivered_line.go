package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factDiscordDelivered is the transcript line of a delivered Discord reply. It
// carries the remote message ids, so a reply to one of them routes back to
// this conversation after a restart, and the identity the delivery history
// shows for it.
const factDiscordDelivered = "discord_delivered"

type discordDeliveredLine struct {
	DeliveryID       seam.OpaqueID `json:"delivery_id"`
	OperationID      seam.OpaqueID `json:"operation_id,omitempty"`
	AttachmentID     seam.OpaqueID `json:"attachment_id"`
	IntegrationID    seam.OpaqueID `json:"integration_id"`
	BotID            string        `json:"bot_id"`
	DMChannelID      string        `json:"dm_channel_id"`
	RemoteMessageIDs []string      `json:"remote_message_ids"`
	// What the delivery history shows of this delivery after a restart. Lines
	// written before these fields existed carry none of them.
	EndpointID             seam.OpaqueID `json:"endpoint_id,omitempty"`
	FrameID                seam.OpaqueID `json:"frame_id,omitempty"`
	AttemptID              seam.OpaqueID `json:"attempt_id,omitempty"`
	OperatorID             string        `json:"operator_id,omitempty"`
	Sequence               int64         `json:"sequence,omitempty"`
	ProjectionRev          int64         `json:"projection_revision,omitempty"`
	ThroughSequence        int64         `json:"through_sequence,omitempty"`
	BindingRev             int64         `json:"binding_revision,omitempty"`
	ConfigRev              int64         `json:"config_revision,omitempty"`
	ObservedConfigRevision int64         `json:"observed_config_revision,omitempty"`
	CredentialGeneration   int64         `json:"credential_generation,omitempty"`
	CursorStartSequence    int64         `json:"cursor_start_sequence,omitempty"`
	CursorStartKnown       bool          `json:"cursor_start_known,omitempty"`
	NextAttemptAt          time.Time     `json:"next_attempt_at,omitempty"`
	FinalProjection        bool          `json:"final_projection,omitempty"`
}

// appendDiscordDeliveredLine appends the transcript line that records a
// delivered Discord reply with its remote message ids. It is durable when it
// returns.
func appendDiscordDeliveredLine(delivery seam.DiscordDelivery, remoteMessageIDs []string, cursorStart int64, cursorStartKnown bool, final ...bool) error {
	return appendDiscordDeliveredLineContext(context.Background(), delivery, remoteMessageIDs, cursorStart, cursorStartKnown, final...)
}

func appendDiscordDeliveredLineContext(ctx context.Context, delivery seam.DiscordDelivery, remoteMessageIDs []string, cursorStart int64, cursorStartKnown bool, final ...bool) error {
	ctx = context.WithoutCancel(ctx)
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record delivered Discord reply %s: %w", delivery.DeliveryID, err)
	}
	line := newDiscordDeliveredLine(delivery, remoteMessageIDs, cursorStart, cursorStartKnown, final...)
	if err := files.AppendFact(ctx, string(delivery.ConversationID), factDiscordDelivered, line); err != nil {
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, string(delivery.ConversationID), factDiscordDelivered, line, err, files); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, string(delivery.ConversationID))
			slog.Warn("discord delivered line append reconciled", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
				"conversation_id", delivery.ConversationID, "remote_message_count", len(remoteMessageIDs))
			return nil
		} else if reconcileErr != nil {
			return errors.Join(fmt.Errorf("conversation: record delivered Discord reply %s: %w", delivery.DeliveryID, err), reconcileErr)
		}
		return fmt.Errorf("conversation: record delivered Discord reply %s: %w", delivery.DeliveryID, err)
	}
	slog.Debug("discord delivered line appended", "module", "conversation", "delivery_id", delivery.DeliveryID,
		"conversation_id", delivery.ConversationID, "remote_message_count", len(remoteMessageIDs))
	return nil
}

func newDiscordDeliveredLine(delivery seam.DiscordDelivery, remoteMessageIDs []string, cursorStart int64, cursorStartKnown bool, final ...bool) discordDeliveredLine {
	return discordDeliveredLine{DeliveryID: delivery.DeliveryID, OperationID: delivery.OperationID, AttachmentID: delivery.AttachmentID,
		IntegrationID: delivery.Destination.IntegrationID, BotID: delivery.Destination.BotID, DMChannelID: delivery.Destination.DMChannelID,
		RemoteMessageIDs: append([]string{}, remoteMessageIDs...), EndpointID: delivery.EndpointID, FrameID: delivery.FrameID,
		AttemptID: delivery.AttemptID, OperatorID: delivery.Destination.OperatorID, Sequence: delivery.Sequence,
		ProjectionRev: delivery.ProjectionRev, ThroughSequence: delivery.ThroughSequence,
		BindingRev: delivery.Destination.BindingRev, ConfigRev: delivery.Destination.ConfigRev,
		ObservedConfigRevision: delivery.ObservedConfigRevision, CredentialGeneration: delivery.CredentialGeneration,
		CursorStartSequence: cursorStart, CursorStartKnown: cursorStartKnown, NextAttemptAt: delivery.NextAttemptAt, FinalProjection: len(final) > 0 && final[0]}
}

// Discord facts found while a transcript file loads wait here: the load runs
// under the transcript lock, and the delivered-line append runs under the
// Discord lock, so they are applied later, before a reply target is resolved.
var discordLoadedFacts struct {
	mu      sync.Mutex
	drain   sync.Mutex
	pending []discordLoadedFact
	indexed []discordIndexReplay
}

type discordLoadedFact struct {
	conversation seam.OpaqueID
	fact         string
	at           time.Time
	value        json.RawMessage
}

// noteDiscordDeliveredLines queues the Discord fact lines (delivered replies,
// bound threads, admitted events) of a freshly loaded transcript. The caller
// holds the transcript lock; this takes only the queue's own lock.
func noteDiscordDeliveredLines(conversationID string, state *transcriptFileState) {
	var found []discordLoadedFact
	for _, l := range state.ordered {
		if l.Kind == factKinds && isDiscordFact(l.Fact) {
			found = append(found, discordLoadedFact{conversation: seam.OpaqueID(conversationID), fact: l.Fact, at: l.At, value: l.Value})
		}
	}
	if len(found) == 0 {
		return
	}
	discordLoadedFacts.mu.Lock()
	discordLoadedFacts.pending = append(discordLoadedFacts.pending, found...)
	discordLoadedFacts.mu.Unlock()
}

// registerLoadedDiscordRoutes applies every queued Discord fact: reply routes,
// thread bindings, event sources and delivery history. The caller must not
// hold the Discord lock.
func registerLoadedDiscordRoutes() error {
	discordLoadedFacts.drain.Lock()
	defer discordLoadedFacts.drain.Unlock()
	if err := registerIndexedDiscordRoutes(); err != nil {
		return err
	}
	discordLoadedFacts.mu.Lock()
	pending := discordLoadedFacts.pending
	discordLoadedFacts.pending = nil
	discordLoadedFacts.mu.Unlock()
	for i, r := range pending {
		if _, err := applyDiscordFact(r.conversation, r.fact, r.at, r.value); err != nil {
			slog.Warn("discord fact rebuild refused", "effect", "the Discord books stay incomplete until the fact is readable", "module", "conversation", "conversation_id", r.conversation,
				"fact", r.fact, "cause", err.Error())
			discordLoadedFacts.mu.Lock()
			discordLoadedFacts.pending = append(pending[i+1:], discordLoadedFacts.pending...)
			discordLoadedFacts.mu.Unlock()
			return err
		}
	}
	return nil
}

func registerIndexedDiscordRoutes() error {
	discordLoadedFacts.mu.Lock()
	pending := discordLoadedFacts.indexed
	discordLoadedFacts.indexed = nil
	discordLoadedFacts.mu.Unlock()
	for i, request := range pending {
		if request.target.book != discordState {
			continue
		}
		if _, _, err := replayIndexedDiscord(context.Background(), request.files, request.target); err != nil {
			slog.Warn("discord indexed replay refused", "module", "conversation",
				"conversation_id", request.target.target.id, "cause", string(inboxIndexCause(err)))
			discordLoadedFacts.mu.Lock()
			discordLoadedFacts.indexed = append(pending[i:], discordLoadedFacts.indexed...)
			discordLoadedFacts.mu.Unlock()
			return err
		}
	}
	return nil
}
