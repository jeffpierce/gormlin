package conversation

import (
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Discord delivery state is in process: cursors, stream projections and the
// delivery attempts of a running host. What is durable is the delivered reply,
// a transcript line carrying the remote message id; reply routing is rebuilt
// from those lines (see join_needs_conv_inbox_discord.go).

type discordCursorKey struct {
	endpoint, integration, conversation seam.OpaqueID
	binding                             int64
}

type discordCursor struct {
	attachment seam.OpaqueID
	start      int64
	through    int64
	active     bool
}

type discordProjectionKey struct {
	endpoint, integration, conversation, operation seam.OpaqueID
	binding                                        int64
}

type discordRouteKey struct{ integration, bot, channel, remote string }

type discordRoute struct{ conversation, attachment seam.OpaqueID }

type discordSource struct {
	principal                       seam.OpaqueID
	bot, operator, channel          string
	payloadDigest, routeDigest      string
	item, conversation              seam.OpaqueID
}

type discordRecord struct {
	delivery seam.DiscordDelivery
	attempts []seam.DiscordDeliveryAttemptReceipt
	created  time.Time
}

type discordMemory struct {
	mu          sync.Mutex
	cursors     map[discordCursorKey]*discordCursor
	projections map[discordProjectionKey]*discordProjection
	deliveries  map[seam.OpaqueID]*discordRecord
	threads     map[discordRouteKey]discordRoute
	messages    map[discordRouteKey]discordRoute
	sources     map[[2]string]discordSource
}

var discordState = &discordMemory{
	cursors: map[discordCursorKey]*discordCursor{}, projections: map[discordProjectionKey]*discordProjection{},
	deliveries: map[seam.OpaqueID]*discordRecord{}, threads: map[discordRouteKey]discordRoute{},
	messages: map[discordRouteKey]discordRoute{}, sources: map[[2]string]discordSource{},
}

// orderedDeliveries lists deliveries newest first; d.mu is held.
func (d *discordMemory) orderedDeliveries(endpoint seam.OpaqueID) []*discordRecord {
	var out []*discordRecord
	for _, r := range d.deliveries {
		if r.delivery.EndpointID == endpoint {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].created.Equal(out[j].created) {
			return out[i].created.After(out[j].created)
		}
		return out[i].delivery.DeliveryID > out[j].delivery.DeliveryID
	})
	return out
}

// RegisterDiscordRoute maps a remote message to its conversation so a reply to
// it routes back. The reply-routing rebuild at load calls this once per
// transcript line that carries a remote message id.
func RegisterDiscordRoute(integration seam.OpaqueID, bot, channel, remoteMessage string, conversation, attachment seam.OpaqueID) error {
	d := discordState
	d.mu.Lock()
	defer d.mu.Unlock()
	key := discordRouteKey{string(integration), bot, channel, remoteMessage}
	if old, ok := d.messages[key]; ok && (old.conversation != conversation || old.attachment != attachment) {
		return catalogError(seam.CodeConversationActionConflict, "discord_remote_message_reused", "A Discord message identity is already mapped to another conversation.")
	}
	d.messages[key] = discordRoute{conversation: conversation, attachment: attachment}
	return nil
}
