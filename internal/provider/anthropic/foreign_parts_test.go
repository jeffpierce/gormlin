package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// encodeChat builds the body in the live codec's steps
// (cmd/gormlin anthropicRequestCodec): transcript projection, then the
// current input, then the request builder.
func encodeChat(req seam.DispatchRequest) (string, BuildReport, error) {
	turns, _ := ProjectTranscriptHistory(TurnsFromTranscript(req.History), req.Binding)
	if req.WorkingTurns != nil {
		turns = append(turns, TurnsFromWorkingSequence(*req.WorkingTurns)...)
	} else {
		turns = append(turns, TurnsFromCanonical(req.Command.Input)...)
	}
	limit := 1024
	raw, report, err := BuildAPIRequestReport(RequestInput{Model: req.Binding.VendorModelID, Binding: req.Binding,
		Capabilities: req.RouteModel.Capabilities, MaxTokens: limit, Messages: turns, EnablePromptCache: true})
	return string(raw), report, err
}

// Jeff's Assistant chat, 2026-12-23: a chat that ran on Gemini was switched to
// Claude and every turn was refused before sending, because Gemini signs text
// and tool calls too.
func TestChatFromAnotherProviderContinuesOnClaude(t *testing.T) {
	for name, sources := range map[string][]string{"gemini": {"gemini"}, "openai": {"openai"}, "both": {"gemini", "openai"}} {
		t.Run(name, func(t *testing.T) {
			wire, report, err := encodeChat(switchtest.Request(switchtest.Binding("anthropic"), sources...))
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			switchtest.CheckForeign(t, wire, sources...)
			if strings.Contains(wire, `"text":""`) {
				t.Errorf("Claude refuses an empty text block: %s", wire)
			}
			if name != "openai" && (!strings.Contains(wire, switchtest.ImageData) || report.Omitted.ForeignParts != 5 || report.Omitted.EmptyText != 2) {
				t.Errorf("Gemini image or omission counts wrong: %+v %s", report.Omitted, wire)
			}
		})
	}
}

// Claude's own thinking still goes back beside a Gemini turn.
func TestOwnThinkingIsKeptInAMixedChat(t *testing.T) {
	wire, _, err := encodeChat(switchtest.Request(switchtest.Binding("anthropic"), "anthropic", "gemini"))
	if err != nil {
		t.Fatal(err)
	}
	switchtest.CheckForeign(t, wire, "gemini")
	if strings.Count(wire, switchtest.Signature("anthropic")) != 2 || !strings.Contains(wire, "anthropic thought") {
		t.Fatalf("own thinking was not replayed: %s", wire)
	}
}

func TestForeignPartsInTheCurrentTurnAreLeftOut(t *testing.T) {
	req := switchtest.Request(switchtest.Binding("anthropic"))
	req.WorkingTurns = switchtest.Entry("gemini").WorkingTurns
	wire, _, err := encodeChat(req)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if strings.Contains(wire, switchtest.Signature("gemini")) || !strings.Contains(wire, "gemini tool result") {
		t.Fatalf("current turn wrong: %s", wire)
	}
}

// Gemini also leaves empty text parts without a signature. Claude answers 400
// to an empty text block, so none is sent.
func TestEmptyAssistantTextIsNotSentToClaude(t *testing.T) {
	req := switchtest.Request(switchtest.Binding("anthropic"))
	req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent("hello"), Response: &seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "reply"}, {Type: seam.ContentBlockText}}}}}
	wire, _, err := encodeChat(req)
	if err != nil || !strings.Contains(wire, "reply") || strings.Contains(wire, `"text":""`) {
		t.Fatalf("err=%v wire=%s", err, wire)
	}
}

// Claude's own format on a block that is not thinking is a damaged history.
func TestOwnPartOnTheWrongBlockIsStillRefused(t *testing.T) {
	for _, format := range []string{seam.AnthropicThinkingSignatureV1, seam.AnthropicRedactedThinkingV1} {
		part := &seam.ProviderPartState{Format: format, Binding: switchtest.Binding("anthropic"), Signature: "sealed"}
		for _, block := range []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "text", ProviderPart: part}, {Type: seam.ContentBlockToolUse,
			ProviderPart: part, ToolCall: &seam.ToolCall{ID: "call", Name: "lookup", Arguments: json.RawMessage(`{}`)}}} {
			req := switchtest.Request(part.Binding)
			req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent("hello"), Response: &seam.Content{Blocks: []seam.ContentBlock{block}}}}
			if _, _, err := encodeChat(req); err == nil || !strings.Contains(err.Error(), "invalid_history_item") {
				t.Errorf("%s on %s: err = %v, want invalid_history_item", format, block.Type, err)
			}
		}
	}
}
