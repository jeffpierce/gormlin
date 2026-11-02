package compatinfo

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

const maxProbeStream = 1 << 20

// streamObservation is what one probe stream showed. Reply text is never kept.
type streamObservation struct {
	Chunks      int
	UsageChunks int
	Reasoning   string // "reasoning", "reasoning_content" or ""
	ErrorInBody bool
}

// observeStream reads an SSE body (bounded) and records the chunk shapes.
func observeStream(body io.Reader) streamObservation {
	var obs streamObservation
	scanner := bufio.NewScanner(io.LimitReader(body, maxProbeStream))
	scanner.Buffer(make([]byte, 0, 64*1024), maxProbeStream)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") { // blank lines and ": comment" keepalives
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				Delta map[string]json.RawMessage `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if present(chunk.Error) {
			obs.ErrorInBody = true
			continue
		}
		obs.Chunks++
		if raw := strings.TrimSpace(string(chunk.Usage)); strings.HasPrefix(raw, "{") {
			obs.UsageChunks++
		}
		for _, choice := range chunk.Choices {
			for _, key := range []string{"reasoning_content", "reasoning"} {
				if obs.Reasoning == "" && nonEmptyString(choice.Delta[key]) {
					obs.Reasoning = key
				}
			}
		}
	}
	return obs
}

func present(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

func nonEmptyString(raw json.RawMessage) bool {
	var s string
	return len(raw) > 0 && json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != ""
}

// usageField: one usage chunk is the include_usage shape we asked for; usage on
// several chunks means the host sends it unasked; none means absent.
func (o streamObservation) usageField() compatdialect.Field {
	switch {
	case o.Chunks == 0:
		return compatdialect.Field{State: compatdialect.Unknown}
	case o.UsageChunks == 0:
		return compatdialect.Observe(compatdialect.UsageAbsent)
	case o.UsageChunks == 1:
		return compatdialect.Observe(compatdialect.UsageRequestIncludeUsage)
	default:
		return compatdialect.Observe(compatdialect.UsageAlways)
	}
}

// reasoningField claims a key only when text arrived under it; a reply with no
// reasoning text proves nothing, so it stays unknown rather than "none".
func (o streamObservation) reasoningField() compatdialect.Field {
	if o.Reasoning == "" {
		return compatdialect.Field{State: compatdialect.Unknown}
	}
	return compatdialect.Observe(o.Reasoning)
}
