package outcome

import "fmt"

// Image basis codes say why images are not sent to the selected model. They
// are Gormlin's own closed vocabulary, shared by the message authority's
// receipts (basis=...) and the sentences below.
const (
	// ImageBasisRoute: the route adapter sends no images for any model, which
	// says nothing about the model itself.
	ImageBasisRoute = "route_adapter_sends_no_images"
	// ImageBasisModel: the model's own retained facts list no image input.
	ImageBasisModel = "model_reports_no_image_input"
	// ImageBasisProvider: the provider rejected this operation's images before
	// generating, although Gormlin's facts did not say the model refuses them.
	ImageBasisProvider = "provider_rejected_multimodal"
)

// imageNotAcceptedCause names why images are not sent to the selected model.
// Like ollamaRejection, the model ID comes from Gormlin's own binding, never
// from transcript or provider text.
func imageNotAcceptedCause(model, basis string) string {
	switch basis {
	case ImageBasisRoute:
		return fmt.Sprintf("Gormlin does not send images to '%s' on this route yet", model)
	case ImageBasisProvider:
		return fmt.Sprintf("The provider rejected images for model '%s'", model)
	}
	return fmt.Sprintf("Model '%s' does not accept images", model)
}

// ImageInputNotAcceptedMessage words the image_input_not_accepted refusal
// with the selected model named; the fixed sentence in refusalSentences is the
// same refusal without a model.
func ImageInputNotAcceptedMessage(model, basis string) string {
	sent := " No request was sent."
	if basis == ImageBasisProvider {
		sent = "" // the provider saw and rejected a request carrying the images
	}
	return imageNotAcceptedCause(model, basis) + ", so this message was not sent." + sent +
		" Remove the attached image to send the text, or choose a model the model picker marks \"Accepts images\"."
}

// ImagesNotSentNotice is the one-time conversation notice shown when images
// are replaced by placeholders for the selected model: earlier images, and an
// image in a message delivered while the model was working. It names the
// model so a later switch to another text-only model is told again.
func ImagesNotSentNotice(model, basis string) string {
	return imageNotAcceptedCause(model, basis) + ", so images in this conversation are not sent to it. " +
		"Gormlin sends a short placeholder in place of each one; every image stays in the saved conversation. " +
		"Choose a model that accepts images to include them again."
}
