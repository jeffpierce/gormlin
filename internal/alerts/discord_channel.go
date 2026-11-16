package alerts

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discordChannelNote is the last Discord channel state logged (Read runs on
// every poll), so a change is logged once.
type discordChannelNote struct {
	mu   sync.Mutex
	last string
}

// discordCapability is the Discord column's state, from the same destination
// read the Discord delivery uses (deliverEvent). With Discord not set up, or set
// up without a direct-message binding, nothing can be sent: the switches read
// Unavailable, and the saved choices are kept so they apply once it is
// connected. Set up but not connected right now is on and degraded, because
// notices wait and are sent when it reconnects.
func (a *Authority) discordCapability(ctx context.Context) seam.AlertChannelCapability {
	out := seam.AlertChannelCapability{Channel: seam.AlertDiscord}
	state, cause := "", ""
	if a.discord == nil {
		out.Reason, state = "Discord is not available right now.", "no_sender"
	} else {
		destination, configured, ready, _, err := a.discord.AlertDestination(ctx)
		switch {
		case err != nil:
			out.Reason, state, cause = "Discord's settings could not be read.", "unreadable", err.Error()
		case !configured || !validAlertDestination(destination):
			out.Reason, state = "Discord is not connected. Set it up in Admin > Integrations.", "not_set_up"
		case !ready:
			out.Supported, out.Degraded, state = true, true, "not_ready"
			out.Reason = "Discord is set up but not connected right now; alerts are sent when it reconnects."
		default:
			out.Supported, state = true, "ready"
			out.Reason = "Alerts are sent to your Discord direct messages."
		}
	}
	a.discordNote.mu.Lock()
	changed := a.discordNote.last != state+"\x00"+cause
	a.discordNote.last = state + "\x00" + cause
	a.discordNote.mu.Unlock()
	if changed {
		a.log.Info("alerts Discord channel state", "module", "alerts", "receipt", true, "state", state,
			"supported", out.Supported, "degraded", out.Degraded, "reason", out.Reason, "cause", cause)
	}
	return out
}
