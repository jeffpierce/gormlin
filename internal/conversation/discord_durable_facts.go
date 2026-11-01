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
// in the conversation's own transcript, so the routing books are the same
// after a restart as before one: the Discord thread bound to the conversation,
// and the inbound event admitted into it (which keeps a redelivered event from
// being admitted twice).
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
	IntegrationID seam.OpaqueID `json:"integration_id"`
	EventID       string        `json:"event_id"`
	BotID         string        `json:"bot_id"`
	OperatorID    string        `json:"operator_id"`
	DMChannelID   string        `json:"dm_channel_id"`
	ItemID        seam.OpaqueID `json:"item_id"`
}

// discordRebuilt counts what applying Discord facts restored.
type discordRebuilt struct{ routes, history, threads, events int }

func (r *discordRebuilt) add(o discordRebuilt) {
	r.routes, r.history, r.threads, r.events = r.routes+o.routes, r.history+o.history, r.threads+o.threads, r.events+o.events
}

func isDiscordFact(name string) bool { return strings.HasPrefix(name, discordFactPrefix) }

// applyDiscordFact restores one Discord fact line into the routing books. A
// fact the books already hold changes nothing.
func applyDiscordFact(conversation seam.OpaqueID, fact string, at time.Time, value json.RawMessage) (discordRebuilt, error) {
	var out discordRebuilt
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
		if _, ok := st.sources[key]; !ok {
			st.sources[key] = discordSource{bot: el.BotID, operator: el.OperatorID, channel: el.DMChannelID, item: el.ItemID, conversation: conversation, rebuilt: true}
			out.events++
		}
		st.mu.Unlock()
	}
	return out, nil
}

func appendDiscordFactLine(conversation seam.OpaqueID, fact string, value any) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record %s for %s: %w", fact, conversation, err)
	}
	return files.AppendFact(context.Background(), string(conversation), fact, value)
}

// appendDiscordThreadBound records that a Discord thread belongs to a conversation.
func appendDiscordThreadBound(conversation seam.OpaqueID, source seam.DiscordSourceEvent, attachment seam.OpaqueID) error {
	return appendDiscordFactLine(conversation, factDiscordThreadBound, discordThreadLine{IntegrationID: source.IntegrationID, BotID: source.BotID,
		DMChannelID: source.DMChannelID, ThreadID: source.RouteIntent.RemoteThreadID, AttachmentID: attachment})
}

// appendDiscordEventAdmitted records that a Discord event became an inbox item
// of a conversation.
func appendDiscordEventAdmitted(conversation seam.OpaqueID, source seam.DiscordSourceEvent, item seam.OpaqueID) error {
	return appendDiscordFactLine(conversation, factDiscordEventAdmitted, discordEventLine{IntegrationID: source.IntegrationID, EventID: source.EventID,
		BotID: source.BotID, OperatorID: source.OperatorID, DMChannelID: source.DMChannelID, ItemID: item})
}
