package anthropic

// Anthropic checks cached prefixes in tools, system, messages order. Keep the
// subscription identity system block untouched, as in the source client; on
// the API-key route there is none, so the first block can anchor the prefix.
//
// Both cache lifetimes are used (project lead, 2026-11-10: "both caches matter"):
//
//   - 1 hour on what a human pause must not lose: the static system/tools
//     prefix and the conversation up to the human's latest message. Cost: a
//     1-hour write is 2x the input price, paid once per turn on that turn's
//     new history. Without it a 6-minute pause re-wrote 454,589 tokens.
//   - 5 minutes on the moving tail of the turn (tool results and replies
//     after that message), where requests are seconds apart and a write is
//     1.25x.
//
// The API requires every 1-hour breakpoint to come before any 5-minute one;
// messageTTL gives that order by construction. One static breakpoint and at
// most three message breakpoints fill the four slots the Messages API allows.
type cacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

const (
	cacheTTLHour       = "1h"
	cacheTTLFiveMinute = "" // the API default; sent as no ttl
)

func ephemeralCacheControl(ttl string) *cacheControl {
	return &cacheControl{Type: "ephemeral", TTL: ttl}
}

func applyPromptCache(body *apiRequest) {
	staticSystem := -1
	for i := len(body.System) - 1; i >= 0; i-- {
		if !body.System[i].Dynamic && !body.System[i].Identity {
			staticSystem = i
			break
		}
	}
	if staticSystem >= 0 {
		body.System[staticSystem].CacheControl = ephemeralCacheControl(cacheTTLHour)
	} else {
		// A deferred tool cannot carry cache_control (API 400); the breakpoint
		// goes on the last tool that loads up front.
		for i := len(body.Tools) - 1; i >= 0; i-- {
			if !body.Tools[i].DeferLoading {
				body.Tools[i].CacheControl = ephemeralCacheControl(cacheTTLHour)
				break
			}
		}
	}

	turnStart := lastHumanMessage(body.Messages)
	messageTTL := func(index int) string {
		if index <= turnStart {
			return cacheTTLHour
		}
		return cacheTTLFiveMinute
	}
	// The final message writes a new history prefix. The preceding user turn
	// supplies another search window when a turn adds many content blocks.
	tagged, turnStartTagged := 0, false
	for i := len(body.Messages) - 1; i >= 0 && tagged < 2; i-- {
		if tagged > 0 && body.Messages[i].Role != "user" {
			continue
		}
		if tagLastCacheableBlock(&body.Messages[i], messageTTL(i)) {
			tagged++
			turnStartTagged = turnStartTagged || i == turnStart
		}
	}
	// The human's latest message is the 1-hour anchor of the turn.
	if turnStart >= 0 && !turnStartTagged {
		tagLastCacheableBlock(&body.Messages[turnStart], cacheTTLHour)
	}
}

// lastHumanMessage is the index of the newest user message that is not a tool
// result: where the current turn began. -1 when there is none.
func lastHumanMessage(messages []apiMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		human := true
		for _, block := range messages[i].Content {
			if block.Type == "tool_result" {
				human = false
				break
			}
		}
		if human {
			return i
		}
	}
	return -1
}

func tagLastCacheableBlock(message *apiMessage, ttl string) bool {
	for i := len(message.Content) - 1; i >= 0; i-- {
		block := &message.Content[i]
		if block.Dynamic || block.Type == "thinking" || block.Type == "redacted_thinking" ||
			(block.Type == "text" && (block.Text == nil || *block.Text == "")) {
			continue
		}
		block.CacheControl = ephemeralCacheControl(ttl)
		return true
	}
	return false
}
