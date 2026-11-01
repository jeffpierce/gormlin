package anthropic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnboundRouteModelReusesSameRouteSignedThinking(t *testing.T) {
	legacy := thinkingBinding()
	selected := legacy
	selected.ModelBindingID = ""
	block := seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: "summary",
		ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Binding: legacy, Signature: "signed-opaque"}}
	wire, err := testBuildAPIRequest(RequestInput{Model: selected.VendorModelID, Binding: selected, MaxTokens: 512,
		Messages: []Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{block,
			{Type: seam.ContentBlockText, Text: "visible answer"}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []struct {
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(wire, &body); err != nil || len(body.Messages) != 1 || len(body.Messages[0].Content) != 2 || body.Messages[0].Content[0].Type != "thinking" {
		t.Fatalf("same-route thinking was not retained: %v %s", err, wire)
	}
	var sink thinkingSink
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: selected.AccountID, RouteInstanceID: selected.RouteInstanceID, RouteTypeID: selected.RouteTypeID,
		RouteGeneration: selected.RouteGeneration, CredentialReference: "credential", CredentialGeneration: 1,
		ConfigurationRevision: 2, BillingLaneID: "payer", VendorModelID: selected.VendorModelID,
		ExecutionMode: selected.ExecutionMode, ObservationID: "observed",
	}, ObservationAt: time.Now().UTC()}
	decodeCtx := withAssistantRouteModel(WithAssistantBinding(context.Background(), selected), choice)
	decoded, err := NewSSECodec(nil).Decode(decodeCtx, strings.NewReader(thinkingTrace(true)), "stream", &sink)
	if err != nil {
		t.Fatalf("new route-model response could not retain its signed parts: %v", err)
	}
	if decoded.AssistantContent == nil || decoded.AssistantContent.Blocks[0].ProviderPart == nil ||
		decoded.AssistantContent.Blocks[0].ProviderPart.RouteModel == nil ||
		*decoded.AssistantContent.Blocks[0].ProviderPart.RouteModel != *choice {
		t.Fatal("signed thinking lost accepted route-model provenance")
	}
}

func TestTranscriptProjectionOmitsCrossModelOpaqueThinking(t *testing.T) {
	legacy := thinkingBinding()
	selected := legacy
	selected.ModelBindingID = ""
	selected.VendorModelID = "claude-sonnet-5"
	block := seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: "private summary",
		ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Binding: legacy, Signature: "signed-opaque"}}
	turns, stats := ProjectTranscriptHistory([]Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{block,
		{Type: seam.ContentBlockText, Text: "visible answer"}}}}}, selected)
	if stats.Omitted != 1 || stats.ForeignTarget != 1 {
		t.Fatalf("projection stats = %+v, want one foreign part omitted", stats)
	}
	wire, err := testBuildAPIRequest(RequestInput{Model: selected.VendorModelID, Binding: selected, MaxTokens: 512, Messages: turns})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "signed-opaque") || strings.Contains(string(wire), "private summary") || !strings.Contains(string(wire), "visible answer") {
		t.Fatalf("cross-model opaque history leaked or visible history lost: %s", wire)
	}
}
