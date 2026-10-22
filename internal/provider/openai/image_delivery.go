package openai

import "github.com/jeffpierce/gormlin/internal/seam"

// DeliversToolResultImagesFor tells the message authority whether images in
// tool results reach the model as media on this route. Today they do not:
// both endpoints carry a tool result as text (request.go builds it with
// provider.ToolResultText), so the authority projects such images as explicit
// text references and never counts them against the request image budget.
// Return true here in the same change that encodes tool-result images as
// image parts, or they will reach the encoder as text references only.
func (*Adapter) DeliversToolResultImagesFor(seam.DispatchRequest) bool { return false }

// DeliversAssistantImagesFor: no assistant image is sent back as image input;
// the encoder writes the shared text note in its place. The one exception is
// decided per block by DeliversAssistantImage.
func (*Adapter) DeliversAssistantImagesFor(seam.DispatchRequest) bool { return false }

// DeliversAssistantImage: an image this exact chat model generated with the
// hosted tool on this account goes back as the Responses image_generation_call
// item, and only while the tool is offered (request_generated_images.go). The
// host reads and budgets exactly those blocks; every other generated image
// (Gemini, Codex, another account or model) stays a reference for the note.
func (*Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	return imageGenerationOffer(req).offered && replayableGeneratedImage(req.Binding, block)
}
