package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// discordRouteReason names how an inbound Discord event picked its conversation,
// for the route decision log line.
func discordRouteReason(intent *seam.DiscordRouteIntent) string {
	switch {
	case intent == nil:
		return "main"
	case intent.RemoteThreadID != "":
		return "thread"
	case intent.RemoteMessageID != "":
		return "reply_to_message"
	default:
		return "main"
	}
}
