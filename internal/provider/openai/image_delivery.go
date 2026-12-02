package openai

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeliversToolResultImagesFor tells the message authority whether images in
// tool results reach the model as media on this route. They do on both
// endpoints whenever the model takes images. On Responses a
// function_call_output's output takes input_text and input_image parts
// (toolResultParts); the project lead, 2026-11-10: a computer_use screenshot
// of Outlook was never attached because this returned false. Chat Completions
// tool messages are text only, so there the images go in one user message
// right after the tool messages (chat_tool_images.go, ruling gormlin:189).
// A model that takes no images gets the text references; the log says so.
func (a *Adapter) DeliversToolResultImagesFor(req seam.DispatchRequest) bool {
	if a.SupportsImageInputFor(req) {
		return true
	}
	logToolResultImagesWithheld(context.Background(), a.log, req, "model_no_vision")
	return false
}

// DeliversAssistantImagesFor: no assistant image is sent back as image input;
// the encoder writes the shared text note in its place. The one exception is
// decided per block by DeliversAssistantImage.
func (*Adapter) DeliversAssistantImagesFor(seam.DispatchRequest) bool { return false }

// DeliversAssistantImage: an earlier generated image, whatever model, account
// or route made it, goes back as a user-side input_image (never the unstored
// image_generation_call item) when this model's recorded capabilities take
// images (provider.GeneratedImageGate, request_generated_images.go). The host
// reads and budgets exactly those blocks; every other one stays a reference
// for the note.
func (*Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	send, _ := provider.GeneratedImageGate(req.RouteModel, block)
	return send
}
