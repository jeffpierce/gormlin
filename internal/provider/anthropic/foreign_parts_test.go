package anthropic

import (
	"encoding/json"
	"strconv"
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

// Gemini signs a part that is only a line break. Claude refuses it as a block
// of its own, so the text beside it carries it; the order of the turn stays.
func TestBlankTextJoinsTheTextBesideIt(t *testing.T) {
	signed := &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: switchtest.Binding("gemini"), Signature: "sealed"}
	text := func(s string, part *seam.ProviderPartState) seam.ContentBlock {
		return seam.ContentBlock{Type: seam.ContentBlockText, Text: s, ProviderPart: part}
	}
	call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ProviderPart: signed, ToolCall: &seam.ToolCall{ID: "call", Name: "lookup", Arguments: json.RawMessage(`{}`)}}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "call", Content: seam.TextContent("found")}}
	for name, c := range map[string]struct {
		blocks []seam.ContentBlock
		want   string
	}{
		"between two lines": {[]seam.ContentBlock{text("a := 1", nil), text("\n", signed), text("b := 2", nil)}, `text "a := 1\n", text "b := 2"`},
		"before the text":   {[]seam.ContentBlock{text("\n", signed), text("\t", nil), text("b := 2", signed)}, `text "\n\tb := 2"`},
		"beside a call":     {[]seam.ContentBlock{text("\n", signed), call, result, text("\n", signed), text("done", nil), text("", signed)}, `tool_use, tool_result, text "\ndone"`},
		"alone":             {[]seam.ContentBlock{text("\n", signed)}, ``},
	} {
		req := switchtest.Request(switchtest.Binding("anthropic"))
		req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent("hello"), Response: &seam.Content{Blocks: c.blocks}}}
		wire, _, err := encodeChat(req)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var body apiRequest
		if err := json.Unmarshal([]byte(wire), &body); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, message := range body.Messages[1:] {
			for _, block := range message.Content {
				switch {
				case block.Text == nil:
					got = append(got, block.Type)
				case *block.Text != "the new message":
					got = append(got, block.Type+" "+strconv.Quote(*block.Text))
				}
			}
		}
		if sent := strings.Join(got, ", "); sent != c.want {
			t.Errorf("%s: sent %s, want %s", name, sent, c.want)
		}
	}
}

// Claude's own format on a block that is not thinking, or a format no provider
// writes, is left off, and the block itself is sent.
func TestDamagedPartIsLeftOff(t *testing.T) {
	for _, format := range []string{seam.AnthropicThinkingSignatureV1, seam.AnthropicRedactedThinkingV1, "", "anthropic.thinking-signature.v0"} {
		part := &seam.ProviderPartState{Format: format, Binding: switchtest.Binding("anthropic"), Signature: "sealed"}
		for _, block := range []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "text", ProviderPart: part}, {Type: seam.ContentBlockToolUse,
			ProviderPart: part, ToolCall: &seam.ToolCall{ID: "call", Name: "lookup", Arguments: json.RawMessage(`{}`)}}} {
			req := switchtest.Request(part.Binding)
			req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent("hello"), Response: &seam.Content{Blocks: []seam.ContentBlock{block}}}}
			if wire, _, err := encodeChat(req); err != nil || strings.Contains(wire, "sealed") || !strings.Contains(wire, `"type":"`+string(block.Type)+`"`) {
				t.Errorf("%s on %s: err=%v wire=%s", format, block.Type, err, wire)
			}
		}
	}
}
