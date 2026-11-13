package openai

import "github.com/jeffpierce/gormlin/internal/seam"

// DeliversToolResultImagesFor tells the message authority whether images in
// tool results reach the model as media on this route. On the Responses
// endpoint they do: a function_call_output's output takes an array of
// input_text and input_image parts (Responses API reference, read 2026-11-10),
// and toolResultParts builds it. The project lead, 2026-11-10: a computer_use screenshot of
// Outlook was captured and never attached, because this returned false and the
// result went as text. Chat Completions tool messages carry text only, so on
// that endpoint the authority still projects such images as text references
// and does not count them against the request image budget.
func (a *Adapter) DeliversToolResultImagesFor(req seam.DispatchRequest) bool {
	return usesResponsesAPI(req.Binding.VendorModelID) && a.SupportsImageInputFor(req)
}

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
