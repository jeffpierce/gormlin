package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cacheTestTurn(role, value string) Turn {
	return Turn{Role: role, Content: seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockText, Text: value,
	}}}}
}

func cacheTestInput() RequestInput {
	return RequestInput{
		Model: "claude-opus-5-5", MaxTokens: 128, EnablePromptCache: true,
		System: []SystemBlock{{Type: "text", Text: "subscription identity", Identity: true}},
		Tools: []map[string]any{
			{"name": "alpha", "input_schema": map[string]any{"type": "object"}},
			{"name": "omega", "input_schema": map[string]any{"type": "object"}},
		},
		Messages: []Turn{
			cacheTestTurn("user", "first"),
			cacheTestTurn("assistant", "reply"),
			cacheTestTurn("user", "second"),
		},
	}
}

func decodeCacheTestRequest(t *testing.T, input RequestInput) apiRequest {
	t.Helper()
	raw, err := testBuildAPIRequest(input)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	var request apiRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return request
}

func hasEphemeralCache(control *cacheControl) bool {
	return control != nil && control.Type == "ephemeral"
}

func TestPromptCacheWritesStableToolPrefixAndMovingHistory(t *testing.T) {
	request := decodeCacheTestRequest(t, cacheTestInput())
	if request.System[0].CacheControl != nil {
		t.Fatal("subscription identity system block was modified")
	}
	if request.Tools[0].CacheControl != nil || !hasEphemeralCache(request.Tools[1].CacheControl) {
		t.Fatal("static cache breakpoint must be on the final tool")
	}
	if !hasEphemeralCache(request.Messages[0].Content[0].CacheControl) ||
		request.Messages[1].Content[0].CacheControl != nil ||
		!hasEphemeralCache(request.Messages[2].Content[0].CacheControl) {
		t.Fatal("moving breakpoints must mark the final and preceding user turns")
	}
	if countCacheBreakpoints(request) != 3 {
		t.Fatalf("cache breakpoint count = %d, want 3", countCacheBreakpoints(request))
	}
}

func TestPromptCacheUsesStandingAgentSystemPrefix(t *testing.T) {
	input := cacheTestInput()
	input.System = append(input.System.([]SystemBlock), SystemBlock{Type: "text", Text: "standing agent"})
	request := decodeCacheTestRequest(t, input)
	if request.System[0].CacheControl != nil ||
		!hasEphemeralCache(request.System[1].CacheControl) ||
		request.Tools[1].CacheControl != nil {
		t.Fatal("static cache breakpoint must follow the standing-agent instructions")
	}
	if countCacheBreakpoints(request) != 3 {
		t.Fatalf("cache breakpoint count = %d, want 3", countCacheBreakpoints(request))
	}
}

func TestPromptCacheKeepsRecoveryOutsideStablePrefix(t *testing.T) {
	input := cacheTestInput()
	input.System = append(input.System.([]SystemBlock),
		SystemBlock{Type: "text", Text: "standing agent"},
		SystemBlock{Type: "text", Text: "failed turn recovery", Dynamic: true})
	request := decodeCacheTestRequest(t, input)
	if request.System[0].CacheControl != nil ||
		!hasEphemeralCache(request.System[1].CacheControl) ||
		request.System[2].CacheControl != nil ||
		request.Tools[1].CacheControl != nil {
		t.Fatal("dynamic recovery moved the stable cache breakpoint")
	}

	input.System = []SystemBlock{
		{Type: "text", Text: "subscription identity", Identity: true},
		{Type: "text", Text: "failed turn recovery", Dynamic: true},
	}
	request = decodeCacheTestRequest(t, input)
	if request.System[0].CacheControl != nil || request.System[1].CacheControl != nil ||
		!hasEphemeralCache(request.Tools[1].CacheControl) {
		t.Fatal("dynamic recovery without standing agent must use the final tool breakpoint")
	}
}

func TestPromptCacheCanBeDisabledForRequestCodecCallers(t *testing.T) {
	input := cacheTestInput()
	input.EnablePromptCache = false
	request := decodeCacheTestRequest(t, input)
	if countCacheBreakpoints(request) != 0 {
		t.Fatalf("cache breakpoint count = %d, want 0", countCacheBreakpoints(request))
	}
}

func countCacheBreakpoints(request apiRequest) int {
	count := 0
	for _, block := range request.System {
		if block.CacheControl != nil {
			count++
		}
	}
	for _, tool := range request.Tools {
		if tool.CacheControl != nil {
			count++
		}
	}
	for _, message := range request.Messages {
		for _, block := range message.Content {
			if block.CacheControl != nil {
				count++
			}
		}
	}
	return count
}
