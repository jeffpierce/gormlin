package anthropic

// Anthropic checks cached prefixes in tools, system, messages order. Keep the
// subscription identity system block untouched, as in the source client; on
// the API-key route there is none, so the first block can anchor the prefix.
// One static breakpoint and two moving message breakpoints use at most three
// of the four slots allowed by the Messages API.
type cacheControl struct {
	Type string `json:"type"`
}

func ephemeralCacheControl() *cacheControl {
	return &cacheControl{Type: "ephemeral"}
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
		body.System[staticSystem].CacheControl = ephemeralCacheControl()
	} else {
		// A deferred tool cannot carry cache_control (API 400); the breakpoint
		// goes on the last tool that loads up front.
		for i := len(body.Tools) - 1; i >= 0; i-- {
			if !body.Tools[i].DeferLoading {
				body.Tools[i].CacheControl = ephemeralCacheControl()
				break
			}
		}
	}

	// The final message writes a new history prefix. The preceding user turn
	// supplies another search window when a turn adds many content blocks.
	tagged := 0
	for i := len(body.Messages) - 1; i >= 0 && tagged < 2; i-- {
		if tagged > 0 && body.Messages[i].Role != "user" {
			continue
		}
		if tagLastCacheableBlock(&body.Messages[i]) {
			tagged++
		}
	}
}

func tagLastCacheableBlock(message *apiMessage) bool {
	for i := len(message.Content) - 1; i >= 0; i-- {
		block := &message.Content[i]
		if block.Dynamic || block.Type == "thinking" || block.Type == "redacted_thinking" ||
			(block.Type == "text" && (block.Text == nil || *block.Text == "")) {
			continue
		}
		block.CacheControl = ephemeralCacheControl()
		return true
	}
	return false
}
