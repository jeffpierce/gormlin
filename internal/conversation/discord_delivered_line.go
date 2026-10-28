package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factDiscordDelivered is the transcript line of a delivered Discord reply. It
// carries the remote message ids, so a reply to one of them routes back to
// this conversation after a restart.
const factDiscordDelivered = "discord_delivered"

type discordDeliveredLine struct {
	DeliveryID       seam.OpaqueID `json:"delivery_id"`
	OperationID      seam.OpaqueID `json:"operation_id,omitempty"`
	AttachmentID     seam.OpaqueID `json:"attachment_id"`
	IntegrationID    seam.OpaqueID `json:"integration_id"`
	BotID            string        `json:"bot_id"`
	DMChannelID      string        `json:"dm_channel_id"`
	RemoteMessageIDs []string      `json:"remote_message_ids"`
}

// appendDiscordDeliveredLine appends the transcript line that records a
// delivered Discord reply with its remote message ids. It is durable when it
// returns.
func appendDiscordDeliveredLine(delivery seam.DiscordDelivery, remoteMessageIDs []string) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record delivered Discord reply %s: %w", delivery.DeliveryID, err)
	}
	line := discordDeliveredLine{DeliveryID: delivery.DeliveryID, OperationID: delivery.OperationID, AttachmentID: delivery.AttachmentID,
		IntegrationID: delivery.Destination.IntegrationID, BotID: delivery.Destination.BotID, DMChannelID: delivery.Destination.DMChannelID,
		RemoteMessageIDs: append([]string{}, remoteMessageIDs...)}
	if err := files.AppendFact(context.Background(), string(delivery.ConversationID), factDiscordDelivered, line); err != nil {
		return fmt.Errorf("conversation: record delivered Discord reply %s: %w", delivery.DeliveryID, err)
	}
	slog.Debug("discord delivered line appended", "module", "conversation", "delivery_id", delivery.DeliveryID,
		"conversation_id", delivery.ConversationID, "remote_message_count", len(remoteMessageIDs))
	return nil
}

// Routes found while a transcript file loads wait here: the load runs under
// the transcript lock, and the delivered-line append runs under the Discord
// lock, so registration happens later, before a reply target is resolved.
var discordLoadedRoutes struct {
	mu      sync.Mutex
	pending []discordLoadedRoute
}

type discordLoadedRoute struct {
	conversation seam.OpaqueID
	line         discordDeliveredLine
}

// noteDiscordDeliveredLines queues the delivered-reply lines of a freshly
// loaded transcript for route registration. The caller holds the transcript
// lock; this takes only the queue's own lock.
func noteDiscordDeliveredLines(conversationID string, state *transcriptFileState) {
	var found []discordLoadedRoute
	for _, l := range state.ordered {
		if l.Kind != factKinds || l.Fact != factDiscordDelivered {
			continue
		}
		var line discordDeliveredLine
		if err := json.Unmarshal(l.Value, &line); err != nil {
			slog.Warn("discord delivered line unreadable", "module", "conversation", "conversation_id", conversationID,
				"entry_id", l.EntryID, "cause", err.Error())
			continue
		}
		found = append(found, discordLoadedRoute{conversation: seam.OpaqueID(conversationID), line: line})
	}
	if len(found) == 0 {
		return
	}
	discordLoadedRoutes.mu.Lock()
	discordLoadedRoutes.pending = append(discordLoadedRoutes.pending, found...)
	discordLoadedRoutes.mu.Unlock()
}

// registerLoadedDiscordRoutes maps every queued delivered reply's remote
// message ids to its conversation. The caller must not hold the Discord lock.
func registerLoadedDiscordRoutes() error {
	discordLoadedRoutes.mu.Lock()
	pending := discordLoadedRoutes.pending
	discordLoadedRoutes.pending = nil
	discordLoadedRoutes.mu.Unlock()
	for i, r := range pending {
		for _, id := range r.line.RemoteMessageIDs {
			if err := RegisterDiscordRoute(r.line.IntegrationID, r.line.BotID, r.line.DMChannelID, id, r.conversation, r.line.AttachmentID); err != nil {
				slog.Warn("discord route rebuild refused", "module", "conversation", "conversation_id", r.conversation,
					"delivery_id", r.line.DeliveryID, "cause", err.Error())
				discordLoadedRoutes.mu.Lock()
				discordLoadedRoutes.pending = append(pending[i+1:], discordLoadedRoutes.pending...)
				discordLoadedRoutes.mu.Unlock()
				return err
			}
		}
		slog.Debug("discord route rebuilt", "module", "conversation", "conversation_id", r.conversation,
			"delivery_id", r.line.DeliveryID, "remote_message_count", len(r.line.RemoteMessageIDs))
	}
	return nil
}
