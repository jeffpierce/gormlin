package anthropic

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// HistoryProjection reports aggregate reasons why provider-private thinking
// parts were omitted from replay. It contains no transcript text or signatures.
type HistoryProjection struct {
	Omitted       int
	Unsigned      int
	ForeignTarget int
	InvalidPart   int
	Unsupported   int
	// BindingEnforced counts completed-turn thinking omitted because Anthropic
	// enforces preserved thinking for this exact route generation and model (thinking_binding.go).
	BindingEnforced int
}

// ProjectTranscriptHistory keeps visible text and tool history, while removing
// thinking parts that cannot be replayed by this exact Anthropic target. The
// durable transcript is untouched; callers use this only on a detached request
// projection. Current user input does not pass through this function.
//
// Once Anthropic has rejected this route generation and model's replayed thinking as
// bound to a different conversation, completed-turn thinking is omitted too:
// Gormlin's system prompt changes between turns, so those blocks are stale, and
// removing that leading run is the vendor's documented way to keep the current
// turn's tool-loop reasoning valid (drop_block alone would drop it as well).
func ProjectTranscriptHistory(turns []Turn, binding seam.BindingCoordinate) ([]Turn, HistoryProjection) {
	projected := make([]Turn, 0, len(turns))
	var stats HistoryProjection
	enforced := rememberedBindingMode(binding) != ""
	for _, turn := range turns {
		if turn.Role != "assistant" {
			projected = append(projected, turn)
			continue
		}
		content := seam.Content{Blocks: make([]seam.ContentBlock, 0, len(turn.Content.Blocks))}
		for _, block := range turn.Content.Blocks {
			if block.Type != seam.ContentBlockReasoning {
				content.Blocks = append(content.Blocks, block)
				continue
			}
			reason := nonReplayableThinkingReason(block, binding)
			if reason == "" && enforced {
				reason = "binding_enforced"
				stats.BindingEnforced++
			}
			if reason == "" {
				content.Blocks = append(content.Blocks, block)
				continue
			}
			stats.Omitted++
			switch reason {
			case "unsigned":
				stats.Unsigned++
			case "foreign_target":
				stats.ForeignTarget++
			case "invalid_part":
				stats.InvalidPart++
			case "unsupported_format":
				stats.Unsupported++
			}
		}
		if len(content.Blocks) != 0 {
			projected = append(projected, Turn{Role: turn.Role, Content: content})
		}
	}
	return projected, stats
}

func nonReplayableThinkingReason(block seam.ContentBlock, binding seam.BindingCoordinate) string {
	part := block.ProviderPart
	if part == nil || part.Signature == "" {
		return "unsigned"
	}
	if !completeAssistantBinding(binding) || !part.Matches(binding) {
		return "foreign_target"
	}
	if len(part.Signature) > 256<<10 ||
		(part.Format == seam.AnthropicRedactedThinkingV1 && block.Text != "") {
		return "invalid_part"
	}
	switch part.Format {
	case seam.AnthropicThinkingSignatureV1, seam.AnthropicRedactedThinkingV1:
		return ""
	default:
		return "unsupported_format"
	}
}

// OmittedParts counts what one request left out of its blocks because another
// provider made it or Claude cannot take it.
type OmittedParts struct {
	ForeignParts int // another provider's opaque parts; the block's own content is sent
	EmptyText    int // assistant text blocks without a visible character (foldBlank)
}

// strip leaves another provider's opaque part off one block: it means nothing
// to Claude, and the block's text, call or image is sent as if it were not
// there. send=false leaves out that provider's reasoning. Only the formats
// other providers write are foreign: Claude's own part on a block that cannot
// have it, and a part whose format is blank or unknown, stay and are refused
// as damage (translateContentBlock).
func (o *OmittedParts) strip(block seam.ContentBlock) (seam.ContentBlock, bool) {
	part := block.ProviderPart
	if part == nil || part.Format != seam.GeminiThoughtSignatureV1 && part.Format != seam.OpenAIEncryptedReasoningV1 {
		return block, true
	}
	o.ForeignParts++
	block.ProviderPart = nil
	return block, block.Type != seam.ContentBlockReasoning
}

// foldBlank takes assistant text without a visible character, which Claude
// refuses as a block of its own. Gemini writes such parts, and their white
// space is content (the line break between two lines of code), so it goes on
// the end of the text before it or, through lead, on the front of the text
// after it. With no text beside it, it separates nothing and is left out.
func (o *OmittedParts) foldBlank(role string, block seam.ContentBlock, lead string, current []apiContentBlock) (seam.ContentBlock, string, bool) {
	if role != "assistant" || block.Type != seam.ContentBlockText || block.ProviderPart != nil {
		return block, "", true
	}
	if strings.TrimSpace(block.Text) != "" {
		block.Text = lead + block.Text
		return block, "", true
	}
	o.EmptyText++
	if n := len(current) - 1; n >= 0 && current[n].Type == "text" {
		joined := *current[n].Text + block.Text
		current[n].Text = &joined
		return block, "", false
	}
	return block, lead + block.Text, false
}
