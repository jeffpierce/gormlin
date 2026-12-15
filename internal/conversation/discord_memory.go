package conversation

import (
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Discord cursors, stream projections and live delivery attempts are in process;
// the routing books (reply routes, bound threads, admitted events) and the delivered
// history are rebuilt from per-conversation Discord journals (see
// discord_durable_facts.go).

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
	bot, operator, channel string
	item, conversation     seam.OpaqueID
	// rebuilt marks a source restored from the journal at start: its inbox
	// item belongs to an earlier process and may be gone.
	rebuilt bool
	queued  bool // the journal records admission after the inbox write
	// lineAt is when the event line a rebuilt source came from was written.
	lineAt       time.Time
	destination  seam.DiscordDestination
	outputStart  int64
	outputPinned bool
	attempt      *discordInboxAttempt
	pendingItem  *seam.InboxItem
}

type discordRecord struct {
	delivery seam.DiscordDelivery
	attempts []seam.DiscordDeliveryAttemptReceipt
	created  time.Time
	// rebuilt marks a row restored from the transcript at start; its rendered
	// chunks are not kept.
	rebuilt bool
	// final is set when the delivery carried the finished reply, which the
	// transcript's result line can render again. nonces are the chunk nonces
	// of a rebuilt row's last sending line.
	final  bool
	nonces []string
	// resumed marks a row rebuilt at boot and then held for a re-send: it
	// has no in-process cursor, but its transcript line names the sequence its
	// finished reply ends at, which is where a reroute continues from.
	resumed bool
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
func (d *discordMemory) orderedDeliveries(_ seam.OpaqueID) []*discordRecord {
	var out []*discordRecord
	for _, r := range d.deliveries {
		out = append(out, r)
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
	if _, exists := d.messages[key]; !exists {
		d.messages[key] = discordRoute{conversation: conversation, attachment: attachment}
	}
	return nil
}
