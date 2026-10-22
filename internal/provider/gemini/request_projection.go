package gemini

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectionStats counts what history projection left off this wire. The
// durable journal keeps every part; these are request-view decisions only.
type projectionStats struct {
	foreignSignatures int // another provider's or another Gemini binding's opaque state
	invalidSignatures int // this binding's own signature failed its bounds
	foreignReasoning  int // reasoning blocks dropped because their state is not ours
	unsignedReasoning int // thought summaries with no signature (presentation only)
	emptyCarriers     int // empty text parts whose only payload was foreign state
	modelMedia        int // model-role media: images replay as a text note, others are left out
	ownImages         int // this binding's own signed images replayed as signed inlineData
	bypassSignatures  int // Gormlin-written notes given the validator bypass on a strict model
}

// signature returns the thought signature this exact binding may echo for a
// block, or "" when it must not be echoed. Per the provider-part continuation
// contract a foreign part is never copied onto this wire and never refused:
// after a switch from OpenAI, Anthropic, Ollama or another Gemini binding the
// visible text and tool history continue without the other model's opaque
// reasoning state. Same-binding signatures are replayed exactly.
func (b *requestBuilder) signature(block seam.ContentBlock) string {
	p := block.ProviderPart
	reasoning := block.Type == seam.ContentBlockReasoning
	if p == nil {
		if reasoning {
			b.plan.projection.unsignedReasoning++
		}
		return ""
	}
	if p.Format != seam.GeminiThoughtSignatureV1 || !p.Matches(b.binding) {
		b.plan.projection.foreignSignatures++
		if reasoning {
			b.plan.projection.foreignReasoning++
		}
		return ""
	}
	maxSignatureBytes := 256 << 10
	if block.Type == seam.ContentBlockImage {
		maxSignatureBytes = maxMediaRecordBytes
	}
	if p.Signature == "" || len(p.Signature) > maxSignatureBytes || strings.ContainsAny(p.Signature, "\r\n\x00") {
		b.plan.projection.invalidSignatures++
		return ""
	}
	return p.Signature
}
