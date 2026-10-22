package gemini

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validatorBypassSignature is Google's documented value for a model-role part
// that Gemini did not generate (Vertex AI "Thought signatures": "You can set
// thought_signature to skip_thought_signature_validator ... as a last
// resort"). Gormlin sets it only on the notes it writes in place of an image
// it cannot send back, and only for a model that validates strictly.
const validatorBypassSignature = "skip_thought_signature_validator"

// ownSignedImage reports an image this exact binding generated and signed,
// stored in the host object store: the one model-role image Gemini takes
// back. Google's image generation guide: image parts in a response carry a
// thoughtSignature, which must be passed back "exactly as received", inside
// the original part. The host hydrates only these (DeliversAssistantImage).
func ownSignedImage(binding seam.BindingCoordinate, block seam.ContentBlock) bool {
	g, p := block.Generated, block.ProviderPart
	return block.Type == seam.ContentBlockImage && g != nil && g.Failure == nil && block.URI != "" &&
		g.Tool == seam.GeneratedToolGeminiInlineData && p != nil && p.Format == seam.GeminiThoughtSignatureV1 &&
		p.Matches(binding) && p.Signature != "" && len(p.Signature) <= maxMediaRecordBytes && !strings.ContainsAny(p.Signature, "\r\n\x00")
}

// strictSignatureModel names the models Google documents as validating every
// signed model part strictly: Gemini 3 image generation and editing ("Missing
// signatures will result in a 400 error"). Gemini 2.5 image models predate
// thought-signature enforcement.
func strictSignatureModel(model string) bool {
	id := strings.TrimPrefix(strings.ToLower(model), "models/")
	return imageOutputModel(id) && !strings.HasPrefix(id, "gemini-2")
}

// DeliversAssistantImage: only this binding's own signed generated images are
// sent back as media, so the host reads and budgets exactly those; every other
// model-role image stays a reference and becomes the shared text note.
func (a *Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	return ownSignedImage(req.Binding, block)
}

// modelImage replays one model-role image. The binding's own signed image
// goes back as inlineData carrying its original signature. Anything else (a
// foreign or failed image, or one whose bytes did not arrive) is the shared
// note; on a strict model that note carries the validator bypass so no model
// part Gormlin wrote goes unsigned.
func (b *requestBuilder) modelImage(block seam.ContentBlock, signature string) wirePart {
	if signature != "" && ownSignedImage(b.binding, block) && hydrated(block.Data) {
		blob, size, _, refusal := inlineBlob(block)
		if refusal == nil {
			b.plan.projection.ownImages++
			b.plan.media.bytes += int64(size)
			return wirePart{InlineData: mustRaw(blob), ThoughtSignature: signature}
		}
		b.plan.media.withhold("model", block, withheldReason[refusal.reason])
	}
	b.plan.projection.modelMedia++
	note := wirePart{Text: provider.GeneratedMediaNote(block), textPresent: true}
	if strictSignatureModel(b.binding.VendorModelID) {
		note.ThoughtSignature = validatorBypassSignature
		b.plan.projection.bypassSignatures++
	}
	return note
}
