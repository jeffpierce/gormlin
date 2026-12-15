package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Besides the delivered reply (discord_delivered), two more Discord facts live
// in the conversation's own Discord fact file (discord_fact_file.go), so the
// routing books are the same after a restart as before one: the Discord thread
// bound to the conversation, and the inbound event admitted into it (which
// keeps a redelivered event from being admitted twice).
const (
	factDiscordThreadBound   = "discord_thread_bound"
	factDiscordEventAdmitted = "discord_event_admitted"
	discordFactPrefix        = "discord_"
)

type discordThreadLine struct {
	IntegrationID seam.OpaqueID `json:"integration_id"`
	BotID         string        `json:"bot_id"`
	DMChannelID   string        `json:"dm_channel_id"`
	ThreadID      string        `json:"thread_id"`
	AttachmentID  seam.OpaqueID `json:"attachment_id"`
}

type discordEventLine struct {
	Queued          bool                     `json:"queued,omitempty"`
	IntegrationID   seam.OpaqueID            `json:"integration_id"`
	EventID         string                   `json:"event_id"`
	BotID           string                   `json:"bot_id"`
	OperatorID      string                   `json:"operator_id"`
	DMChannelID     string                   `json:"dm_channel_id"`
	ItemID          seam.OpaqueID            `json:"item_id"`
	Destination     *seam.DiscordDestination `json:"output_destination,omitempty"`
	OutputStart     int64                    `json:"output_start,omitempty"`
	PendingItem     *seam.InboxItem          `json:"pending_item,omitempty"`
	PendingSend     *seam.SendCommand        `json:"pending_send,omitempty"`
	PendingOrigin   *seam.AcceptedOrigin     `json:"pending_origin,omitempty"`
	PendingEndpoint *seam.SurfaceEndpoint    `json:"pending_endpoint,omitempty"`
}

// discordRebuilt counts what applying Discord facts restored.
type discordRebuilt struct{ routes, history, threads, events int }

func (r *discordRebuilt) add(o discordRebuilt) {
	r.routes, r.history, r.threads, r.events = r.routes+o.routes, r.history+o.history, r.threads+o.threads, r.events+o.events
}

func isDiscordFact(name string) bool { return strings.HasPrefix(name, discordFactPrefix) }

// applyDiscordFact restores one Discord fact line into the routing books. A
// fact the books already hold changes nothing, except a later event line for
// the same event (sourceFromLine).
func applyDiscordFact(conversation seam.OpaqueID, fact string, at time.Time, value json.RawMessage) (discordRebuilt, error) {
	var out discordRebuilt
	if discordConversationGone(string(conversation)) {
		return out, nil
	}
	switch fact {
	case factDiscordDelivered:
		var dl discordDeliveredLine
		if err := json.Unmarshal(value, &dl); err != nil {
			slog.Warn("discord delivered line unreadable", "module", "discord", "conversation_id", conversation, "cause", err.Error())
			return out, nil
		}
		for _, id := range dl.RemoteMessageIDs {
			if err := RegisterDiscordRoute(dl.IntegrationID, dl.BotID, dl.DMChannelID, id, conversation, dl.AttachmentID); err != nil {
				return out, err
			}
			out.routes++
		}
		if restoreDiscordHistory(conversation, at, dl, "delivered", "") {
			out.history++
		}
	case factDiscordDeliveryAttempt:
		var al discordAttemptLine
		if err := json.Unmarshal(value, &al); err != nil {
			slog.Warn("discord delivery attempt line unreadable", "module", "discord", "conversation_id", conversation, "cause", err.Error())
			return out, nil
		}
		status, cause := restoredAttemptState(al)
		if restoreDiscordHistory(conversation, at, al.discordDeliveredLine, status, cause) {
			out.history++
		}
		if status == "sending" {
			noteRebuiltSending(al)
		}
	case factDiscordRerouted:
		var rl discordRerouteLine
		if err := json.Unmarshal(value, &rl); err != nil {
			slog.Warn("discord reroute line unreadable", "module", "discord", "conversation_id", conversation, "cause", err.Error())
			return out, nil
		}
		if restoreDiscordReroute(conversation, at, rl) {
			out.history++
		}
	case factDiscordThreadBound:
		var tl discordThreadLine
		if err := json.Unmarshal(value, &tl); err != nil {
			slog.Warn("discord thread line unreadable", "module", "discord", "conversation_id", conversation, "cause", err.Error())
			return out, nil
		}
		st := discordState
		st.mu.Lock()
		key := discordRouteKey{string(tl.IntegrationID), tl.BotID, tl.DMChannelID, tl.ThreadID}
		if _, ok := st.threads[key]; !ok {
			st.threads[key] = discordRoute{conversation: conversation, attachment: tl.AttachmentID}
			out.threads++
		}
		st.mu.Unlock()
	case factDiscordEventAdmitted:
		var el discordEventLine
		if err := json.Unmarshal(value, &el); err != nil {
			slog.Warn("discord event line unreadable", "module", "discord", "conversation_id", conversation, "cause", err.Error())
			return out, nil
		}
		st := discordState
		st.mu.Lock()
		key := [2]string{string(el.IntegrationID), el.EventID}
		prior, held := st.sources[key]
		replaces := held && sourceFromLine(prior, el.ItemID, at)
		if held && prior.rebuilt && prior.item == el.ItemID && el.Queued {
			prior.queued = true
			st.sources[key] = prior
		}
		if !held || replaces {
			if el.PendingItem != nil && el.PendingSend != nil {
				el.PendingItem.Send = el.PendingSend
				el.PendingSend.Origin = el.PendingOrigin
				if el.PendingOrigin != nil && el.PendingEndpoint != nil {
					el.PendingOrigin.Endpoint = *el.PendingEndpoint
				}
			}
			st.sources[key] = discordSource{bot: el.BotID, operator: el.OperatorID, channel: el.DMChannelID, item: el.ItemID, conversation: conversation, rebuilt: true, queued: el.Queued, lineAt: at, pendingItem: el.PendingItem}
			if el.Destination != nil {
				x := st.sources[key]
				x.destination, x.outputStart, x.outputPinned = *el.Destination, el.OutputStart, true
				st.sources[key] = x
			}
			out.events++
		}
		st.mu.Unlock()
		if replaces {
			slog.Info("discord event source replaced by a later line", "module", "discord", "integration_id", el.IntegrationID, "event_id", el.EventID,
				"item_id", el.ItemID, "conversation_id", conversation, "replaced_item_id", prior.item, "replaced_conversation_id", prior.conversation,
				"cause", "event_readmitted_under_a_new_item", "effect", "a redelivery of this event is answered with the later item")
		}
	}
	return out, nil
}

// sourceFromLine reports whether an event line for item, written at at,
// replaces the source the books hold for its event. A readmission whose earlier
// item was not found writes a second line under a new item, possibly in another
// conversation (discord_inbox.go), so the later line wins over one an earlier
// line rebuilt. A line never replaces a source this process admitted, nor its
// own item again: a loaded transcript's lines are applied again
// (registerLoadedDiscordRoutes), and that must keep what the books learned
// since.
func sourceFromLine(prior discordSource, item seam.OpaqueID, at time.Time) bool {
	return prior.rebuilt && prior.item != item && !at.Before(prior.lineAt)
}

func appendDiscordFactLine(conversation seam.OpaqueID, fact string, value any) error {
	return appendDiscordFactLineContext(context.Background(), conversation, fact, value)
}

func appendDiscordFactLineContext(ctx context.Context, conversation seam.OpaqueID, fact string, value any) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record %s for %s: %w", fact, conversation, err)
	}
	return files.AppendFact(context.WithoutCancel(ctx), string(conversation), fact, value)
}

// appendDiscordThreadBound records that a Discord thread belongs to a conversation.
func appendDiscordThreadBound(conversation seam.OpaqueID, source seam.DiscordSourceEvent, attachment seam.OpaqueID) error {
	return appendDiscordThreadBoundContext(context.Background(), conversation, source, attachment)
}

func appendDiscordThreadBoundContext(ctx context.Context, conversation seam.OpaqueID, source seam.DiscordSourceEvent, attachment seam.OpaqueID) error {
	return appendDiscordFactLineContext(ctx, conversation, factDiscordThreadBound, discordThreadLine{IntegrationID: source.IntegrationID, BotID: source.BotID,
		DMChannelID: source.DMChannelID, ThreadID: source.RouteIntent.RemoteThreadID, AttachmentID: attachment})
}

// appendDiscordEventAdmitted records that a Discord event became an inbox item
// of a conversation.
func appendDiscordEventAdmitted(conversation seam.OpaqueID, source seam.DiscordSourceEvent, item seam.OpaqueID, starts ...int64) error {
	return appendDiscordEventAdmittedContext(context.Background(), conversation, source, item, starts...)
}

func appendDiscordEventAdmittedContext(ctx context.Context, conversation seam.OpaqueID, source seam.DiscordSourceEvent, item seam.OpaqueID, starts ...int64) error {
	start := int64(0)
	if len(starts) > 0 {
		start = starts[0]
	}
	return appendDiscordFactLineContext(ctx, conversation, factDiscordEventAdmitted, discordEventLine{IntegrationID: source.IntegrationID, EventID: source.EventID,
		BotID: source.BotID, OperatorID: source.OperatorID, DMChannelID: source.DMChannelID, ItemID: item, OutputStart: start, Destination: &seam.DiscordDestination{IntegrationID: source.IntegrationID, BotID: source.BotID, OperatorID: source.OperatorID, DMChannelID: source.DMChannelID, BindingRev: source.BindingRev, ConfigRev: source.ConfigRev}})
}
