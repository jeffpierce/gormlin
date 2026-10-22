package gemini

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OutputMediaFor: a Gemini image-output model makes images; the other chat
// models on this route do not (seam.OutputMediaReporter).
func (a *Adapter) OutputMediaFor(req seam.DispatchRequest) seam.OutputMediaCapability {
	if imageOutputModel(req.Binding.VendorModelID) {
		return seam.OutputMediaCapability{Images: seam.OutputImagesAvailable, Reason: "image_output_model",
			Generator: strings.TrimPrefix(req.Binding.VendorModelID, "models/")}
	}
	return seam.OutputMediaCapability{Images: seam.OutputImagesModelUnsupported, Reason: "text_output_model"}
}

// inlineImage keeps an image an image-output Gemini model returned as
// inlineData: it is stored through the dispatch's host media store
// (seam/generated_media.go) and becomes an assistant image block, or a named
// failure block when it could not be kept. Other media (audio) still end the
// turn by name. Gemini parts have no item ids, so none is invented.
//
// A part marked thought is one of the interim "thought images" Gemini 3 image
// models always make while they reason (Google's image generation guide:
// thinking "cannot be disabled in the API"; "up to two interim images"; such
// parts carry no signature and are not charged). It is neither the reply's
// image nor content: it is counted for the dispatch receipt and skipped, and
// the turn goes on to the final, signed, non-thought image.
func (d *decoder) inlineImage(p wirePart, state *seam.ProviderPartState) (*seam.ContentBlock, error) {
	if p.Thought && p.FunctionCall == nil && p.FunctionResponse == nil {
		d.tally.thoughtImages++
		if state != nil {
			d.tally.signedThoughtImages++
		}
		return nil, nil
	}
	if p.Text != "" || p.FunctionCall != nil || p.FunctionResponse != nil || rawPresent(p.FileData) ||
		rawPresent(p.ExecutableCode) || rawPresent(p.CodeExecutionResult) || rawPresent(p.VideoMetadata) {
		return nil, &protocolError{reason: "unsupported_response_part"}
	}
	var blob struct {
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	}
	if json.Unmarshal(p.InlineData, &blob) != nil {
		return nil, &protocolError{reason: "unsupported_response_part"}
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(blob.MimeType)), "image/") {
		return nil, &protocolError{reason: "image_output_unsupported"}
	}
	media := seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData, RouteTypeID: d.binding.RouteTypeID,
		AccountID: d.binding.AccountID, Model: strings.TrimPrefix(d.binding.VendorModelID, "models/")}
	var block seam.ContentBlock
	data, _, err := provider.DecodeGeneratedBase64(blob.Data)
	if err != nil {
		block = provider.FailedGeneratedImage(d.ctx, d.req.ModelMedia, "", media, "invalid_image_payload",
			"Gemini's image payload could not be decoded.")
	} else {
		block, _ = provider.RecordGeneratedImage(d.ctx, d.req.ModelMedia, seam.GeneratedImage{Data: data,
			MediaType: strings.ToLower(strings.TrimSpace(blob.MimeType)), Media: media})
	}
	block.ProviderPart = state
	d.tally.images++
	return &block, nil
}
