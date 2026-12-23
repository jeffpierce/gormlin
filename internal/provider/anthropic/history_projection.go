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
	EmptyText    int // assistant text blocks with nothing to say
}

// strip leaves another provider's opaque part off one block: it means nothing
// to Claude, and the block's text, call or image is sent as if it were not
// there. send=false leaves out a block that then has nothing to send: another
// provider's reasoning, or text that only carried its signature. Claude
// refuses an empty text block, so one without a part (Gemini writes those too)
// is left out of an assistant turn as well. Claude's own parts stay as they
// are, and one on a block that cannot have it is still refused as damage
// (translateContentBlock).
func (o *OmittedParts) strip(role string, block seam.ContentBlock) (seam.ContentBlock, bool) {
	part := block.ProviderPart
	foreign := part != nil && part.Format != seam.AnthropicThinkingSignatureV1 && part.Format != seam.AnthropicRedactedThinkingV1
	if foreign {
		o.ForeignParts++
		block.ProviderPart = nil
		if role == "assistant" && block.Type == seam.ContentBlockReasoning {
			return block, false
		}
	}
	if role == "assistant" && block.Type == seam.ContentBlockText && block.ProviderPart == nil &&
		(block.Text == "" || (foreign && strings.TrimSpace(block.Text) == "")) {
		o.EmptyText++
		return block, false
	}
	return block, true
}
