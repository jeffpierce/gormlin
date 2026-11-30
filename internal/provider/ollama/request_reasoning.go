package ollama

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const foreignReasoningSourceLimit = 4

// foreignReasoning counts reasoning blocks left out of one Ollama request
// because they carry another provider's structured reasoning state. Ollama's
// thinking field is plain text with no continuation slot, so an OpenAI
// Responses reasoning item (encrypted continuation plus its JSON summary in
// Data, "[]" when the summary is empty) or an Anthropic redacted_thinking block
// (encrypted bytes, no text) has no faithful Ollama form. The durable
// transcript keeps the block; only this detached request omits it.
// It holds counts and model IDs, never transcript text or continuation bytes.
type foreignReasoning struct {
	omitted, openAIEncrypted, redactedThinking, structuredData int
	summaryTextBytes                                           int
	sourceModels                                               []string
}

// reasoning imports a plain-text reasoning block as Ollama thinking, omits a
// foreign structured one, and refuses only a block that is malformed anywhere.
func (b *requestBuilder) reasoning(role string, block seam.ContentBlock, current *wireMessage) error {
	if role != "assistant" || block.ToolCall != nil || block.ToolResult != nil || hasMediaMetadata(block) {
		return fail("unsupported_reasoning_block")
	}
	part := block.ProviderPart
	switch {
	case part != nil && part.Format == seam.OpenAIEncryptedReasoningV1:
		b.foreign.openAIEncrypted++
	case part != nil && part.Format == seam.AnthropicRedactedThinkingV1:
		b.foreign.redactedThinking++
	case len(block.Data) != 0:
		b.foreign.structuredData++
	default:
		// Ollama's own thinking, or another provider's visible thinking text
		// whose opaque ProviderPart Ollama never forwards.
		current.Thinking += block.Text
		return nil
	}
	b.foreign.omitted++
	b.foreign.summaryTextBytes += len(block.Text)
	if part != nil {
		b.foreign.noteSource(part.Binding.VendorModelID)
	}
	return nil
}

func (f *foreignReasoning) noteSource(model string) {
	if model == "" || len(f.sourceModels) >= foreignReasoningSourceLimit {
		return
	}
	for _, seen := range f.sourceModels {
		if seen == model {
			return
		}
	}
	f.sourceModels = append(f.sourceModels, model)
}

// note records the omission on the attempt's event: foreign reasoning blocks
// cannot be represented to Ollama, so they leave the request, not the
// durable transcript.
func (f foreignReasoning) note(u *diag.Unit) {
	if f.omitted == 0 {
		return
	}
	note(u, "foreign_reasoning", "omitted", f.omitted, "openai_encrypted", f.openAIEncrypted,
		"anthropic_redacted_thinking", f.redactedThinking, "structured_data", f.structuredData,
		"summary_text_bytes", f.summaryTextBytes, "source_vendor_models", f.sourceModels)
}
