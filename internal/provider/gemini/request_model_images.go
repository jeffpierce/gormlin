package gemini

import (
	"encoding/json"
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

// DeliversAssistantImage: this binding's own signed generated images go back
// as signed model-role media; any other earlier generated image (another
// model, account or route) goes back as user-role inlineData when this
// model's recorded capabilities take images (provider.GeneratedImageGate).
// The host reads and budgets exactly those; every other model-role image
// stays a reference and becomes the shared text note.
func (a *Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	send, _ := provider.GeneratedImageGate(req.RouteModel, block)
	return ownSignedImage(req.Binding, block) || send
}

// modelImage replays one model-role image. The binding's own signed image
// goes back as inlineData carrying its original signature. Another earlier
// generated image the model can take moves to a user-role content after this
// turn (userSideImage). Anything else (a failed image, a model that takes no
// images, bytes that did not arrive) is the shared note; on a strict model
// that note carries the validator bypass so no model part Gormlin wrote goes
// unsigned.
func (b *requestBuilder) modelImage(block seam.ContentBlock, signature string) []wirePart {
	if signature != "" && ownSignedImage(b.binding, block) && hydrated(block.Data) {
		blob, size, _, refusal := inlineBlob("model", block)
		if refusal == nil {
			b.plan.projection.ownImages++
			b.plan.media.bytes += int64(size)
			b.plan.generated.Sent(block, "")
			return []wirePart{{InlineData: mustRaw(blob), ThoughtSignature: signature}}
		}
		b.plan.media.withhold("model", block, withheldReason[refusal.reason])
	}
	if b.userSideImage(block) {
		return nil
	}
	b.plan.projection.modelMedia++
	note := wirePart{Text: provider.GeneratedMediaNote(block), textPresent: true}
	if strictSignatureModel(b.binding.VendorModelID) {
		note.ThoughtSignature = validatorBypassSignature
		b.plan.projection.bypassSignatures++
	}
	return []wirePart{note}
}

// userSideImage holds one earlier generated image as user-role parts (the
// attached note, then inlineData) when the gate passes and its bytes encode;
// otherwise it records why the note goes instead and returns false.
func (b *requestBuilder) userSideImage(block seam.ContentBlock) bool {
	send, reason := provider.GeneratedImageGate(b.route, block)
	if send {
		data, mediaType, sizeReason, ok := provider.GeneratedImageBytes(block, geminiInlineLimit)
		reason = sizeReason
		if ok {
			sent := block
			sent.MediaType, sent.Size = mediaType, 0
			sent.Data, _ = json.Marshal(map[string]string{"encoding": "base64", "data": data})
			blob, size, _, refusal := inlineBlob("model", sent) // GIF becomes its first frame in PNG
			if refusal == nil {
				note := provider.GeneratedImageAttachedNote(block, sizeReason == provider.ReplayTooLargeDownscaled)
				b.pending = append(b.pending, wirePart{Text: note, textPresent: true}, wirePart{InlineData: mustRaw(blob)})
				b.held = append(b.held, provider.HeldGeneratedImage{Block: block, SizeReason: sizeReason})
				b.heldSize += int64(size)
				return true
			}
			reason = provider.ReplayBytesMissing
			if refusal.reason == "image_too_large" || refusal.reason == "image_over_request_bound" {
				reason = provider.ReplayTooLargeNote
			}
		}
	}
	b.plan.generated.Noted(block, reason)
	return false
}

// flushPending places the held user-side images once every function call so
// far has its response, so nothing lands between a call and its response.
func (b *requestBuilder) flushPending() {
	if len(b.pending) == 0 || b.answered < len(b.calls) {
		return
	}
	b.contents = append(b.contents, wireContent{Role: "user", Parts: b.pending})
	b.plan.media.bytes += b.heldSize
	b.plan.media.userParts += len(b.held)
	b.plan.generated.Placed(b.held)
	b.pending, b.held, b.heldSize = nil, nil, 0
}

// finishPending runs after the last turn. Images still held wait on a
// function call that never got its response: placing them would split that
// call from its response, so each goes as the note (reason
// call_without_result) in a user-role content at the end instead of being
// dropped.
func (b *requestBuilder) finishPending() {
	if len(b.held) == 0 {
		return
	}
	parts := []wirePart{}
	for _, note := range b.plan.generated.Unplaced(b.held) {
		parts = append(parts, wirePart{Text: note, textPresent: true})
	}
	if n := len(b.contents); n > 0 && b.contents[n-1].Role == "user" {
		b.contents[n-1].Parts = append(b.contents[n-1].Parts, parts...)
	} else {
		b.contents = append(b.contents, wireContent{Role: "user", Parts: parts})
	}
	b.pending, b.held, b.heldSize = nil, nil, 0
}
