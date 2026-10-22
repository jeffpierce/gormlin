package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestAnthropicKeyframeIsCurrentUserContentAndSystemStaysStable(t *testing.T) {
	codec := anthropicRequestCodec{maxTokens: 1024, definitions: func() []tools.ToolDefinition { return nil }}
	request := seam.DispatchRequest{
		Command:         seam.SendCommand{Input: seam.TextContent("question")},
		Binding:         seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"},
		AgentDefinition: &seam.StandingAgentDefinition{Instructions: "Prime instructions"},
		Keyframe:        "[Gormlin harness keyframe] first",
	}
	firstRaw, err := codec.EncodeBody(request)
	if err != nil {
		t.Fatal(err)
	}
	request.Keyframe = "[Gormlin harness keyframe] second"
	secondRaw, err := codec.EncodeBody(request)
	if err != nil {
		t.Fatal(err)
	}
	var first, second struct {
		System []struct {
			Text string `json:"text"`
		} `json:"system"`
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Text         string          `json:"text"`
				CacheControl json.RawMessage `json:"cache_control"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(firstRaw, &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(secondRaw, &second); err != nil {
		t.Fatal(err)
	}
	if len(first.System) != 2 || len(second.System) != 2 ||
		first.System[0].Text != second.System[0].Text || first.System[1].Text != second.System[1].Text ||
		strings.Contains(first.System[1].Text, "keyframe") {
		t.Fatalf("dynamic keyframe changed stable system: first=%#v second=%#v", first.System, second.System)
	}
	if len(first.Messages) != 1 || first.Messages[0].Role != "user" ||
		len(first.Messages[0].Content) != 2 ||
		first.Messages[0].Content[1].Text != "\n\n[Gormlin harness keyframe] first" ||
		second.Messages[0].Content[1].Text != "\n\n[Gormlin harness keyframe] second" {
		t.Fatalf("keyframe missing from current user turn: first=%#v second=%#v", first.Messages, second.Messages)
	}
	if len(first.Messages[0].Content[0].CacheControl) == 0 ||
		len(first.Messages[0].Content[1].CacheControl) != 0 ||
		len(second.Messages[0].Content[0].CacheControl) == 0 ||
		len(second.Messages[0].Content[1].CacheControl) != 0 {
		t.Fatal("cache breakpoint must precede the changing keyframe")
	}
}
