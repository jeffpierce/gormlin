package openai

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// encodeChat builds the body each of the three OpenAI wires sends.
func encodeChat(t *testing.T, wire string, sources ...string) string {
	t.Helper()
	binding := switchtest.Binding("openai")
	switch wire {
	case "subscription":
		binding.RouteTypeID = SubscriptionRouteType
	case "chat":
		binding.VendorModelID = "gpt-4.1"
	}
	body, _, err := encodeRequest(switchtest.Request(binding, sources...), nil)
	if err == nil && wire == "subscription" {
		body, err = encodeSubscriptionResponsesRequest(body)
	} else if err == nil && wire == "responses" {
		body, err = encodeResponsesRequest(body)
	}
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	return string(body)
}

func TestChatFromAnotherProviderContinuesOnOpenAI(t *testing.T) {
	for _, wire := range []string{"responses", "subscription", "chat"} {
		for name, sources := range map[string][]string{"gemini": {"gemini"}, "anthropic": {"anthropic"}, "both": {"gemini", "anthropic"}} {
			t.Run(wire+"/"+name, func(t *testing.T) {
				body := encodeChat(t, wire, sources...)
				switchtest.CheckForeign(t, body, sources...)
				if name != "anthropic" && !strings.Contains(body, switchtest.ImageData) {
					t.Errorf("the Gemini image is missing: %s", body)
				}
			})
		}
	}
}

func TestOwnReasoningIsKeptInAMixedChat(t *testing.T) {
	body := encodeChat(t, "responses", "openai", "gemini", "anthropic")
	switchtest.CheckForeign(t, body, "gemini", "anthropic")
	if strings.Count(body, switchtest.Signature("openai")) != 1 {
		t.Fatalf("own reasoning was not replayed: %s", body)
	}
}

// An own reasoning part whose summary is damaged is still refused.
func TestDamagedOwnReasoningIsStillRefused(t *testing.T) {
	req := switchtest.Request(switchtest.Binding("openai"), "openai")
	req.History.Entries[0].WorkingTurns.Turns[1].Content.Blocks[0].Data = []byte(`{"not":"a summary"}`)
	if _, _, err := encodeRequest(req, func() []seam.ToolDefinition { return nil }); err == nil || !strings.Contains(err.Error(), "invalid_reasoning_summary") {
		t.Fatalf("err = %v, want invalid_reasoning_summary", err)
	}
}
