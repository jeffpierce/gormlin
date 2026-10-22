package message

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One bounded provider response can span 64 MiB even though one media record
// is capped at 40 MiB; allow its canonical assistant content to fit as well.
const maxProviderContinuationContentBytes = 64 << 20

// Capture exact canonical assistant parts once, before any requested tool runs.
// Presentation deltas may coalesce text; they cannot preserve signed boundaries.
func (a *Authority) retainProviderParts(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence, outcome seam.DispatchOutcome) error {
	if outcome.AssistantContent == nil {
		return nil
	}
	if working == nil || job.binding.ExecutionMode != seam.ExecutionModeOrdinary || a.live == nil {
		return errors.New("provider continuation requires the ordinary working-turn journal")
	}
	if err := validateProviderParts(*outcome.AssistantContent, outcome.ToolCalls, job.binding); err != nil {
		return err
	}
	return a.ordinaryRecordAssistant(ctx, job, working, outcome.AssistantContent.Blocks)
}

func validateProviderParts(content seam.Content, calls []seam.ToolCall, binding seam.BindingCoordinate) error {
	raw, err := json.Marshal(content)
	if err != nil || len(raw) > maxProviderContinuationContentBytes || len(content.Blocks) > 4096 {
		return errors.New("provider continuation content exceeds bounds")
	}
	index := 0
	for _, block := range content.Blocks {
		if p := block.ProviderPart; p != nil {
			maxSignatureBytes := 256 << 10
			if p.Format == seam.GeminiThoughtSignatureV1 && block.Type == seam.ContentBlockImage {
				maxSignatureBytes = seam.MaxProviderPartSignatureBytes
			}
			validFormat := p.Format == seam.GeminiThoughtSignatureV1 ||
				((p.Format == seam.AnthropicThinkingSignatureV1 || p.Format == seam.AnthropicRedactedThinkingV1 || p.Format == seam.OpenAIEncryptedReasoningV1) && block.Type == seam.ContentBlockReasoning)
			if !validFormat || !p.Matches(binding) || p.Signature == "" || len(p.Signature) > maxSignatureBytes ||
				(p.Format == seam.AnthropicRedactedThinkingV1 && block.Text != "") {
				return errors.New("provider part continuation scope invalid")
			}
		}
		if block.Type == seam.ContentBlockToolResult || block.ToolResult != nil {
			return errors.New("provider assistant content cannot invent tool results")
		}
		if block.ToolCall != nil {
			if block.Type != seam.ContentBlockToolUse || index >= len(calls) {
				return errors.New("provider assistant tool set mismatch")
			}
			got, want := *block.ToolCall, calls[index]
			if got.ID != want.ID || got.IDSource != want.IDSource || got.Name != want.Name || got.Index != want.Index || string(got.Arguments) != string(want.Arguments) {
				return errors.New("provider assistant tool correlation mismatch")
			}
			index++
		}
	}
	if index != len(calls) {
		return errors.New("provider assistant tool set incomplete")
	}
	return nil
}

// Exact assistant parts are already retained. Append only actual host results;
// their call IDs refer back to that single assistant turn, including parallel calls.
func ordinaryRoundBlocks(outcome seam.DispatchOutcome, fallback []seam.ContentBlock) []seam.ContentBlock {
	if outcome.AssistantContent == nil {
		return fallback
	}
	results := make([]seam.ContentBlock, 0)
	for _, block := range fallback {
		if block.Type == seam.ContentBlockToolResult {
			results = append(results, block)
		}
	}
	return results
}

func ordinaryFinalBlocks(adapter seam.ProviderAdapter, outcome seam.DispatchOutcome, fallback []seam.ContentBlock) []seam.ContentBlock {
	owner, exact := adapter.(seam.CanonicalAssistantContentOwner)
	if outcome.AssistantContent != nil || (exact && owner.OwnsAssistantContent()) {
		return nil
	}
	return fallback
}

func hasProviderParts(content seam.Content, depth int) bool {
	if depth > 16 {
		return true
	}
	for _, block := range content.Blocks {
		if block.ProviderPart != nil || (block.ToolResult != nil && hasProviderParts(block.ToolResult.Content, depth+1)) {
			return true
		}
	}
	return false
}
