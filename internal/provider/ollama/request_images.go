package ollama

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imageInputFact reads the selected model's retained input modalities. A
// reported list is known (with or without "image"); none reported is unknown.
func imageInputFact(req seam.DispatchRequest) (accepts, known bool) {
	if req.RouteModel == nil || req.RouteModel.Capabilities == nil || len(req.RouteModel.Capabilities.InputModalities) == 0 {
		return false, false
	}
	for _, modality := range req.RouteModel.Capabilities.InputModalities {
		if modality == "image" {
			return true, true
		}
	}
	return false, true
}

// imageInputFactName names the retained modality fact a request was built
// under, for the dispatch and rejection log lines.
func imageInputFactName(req seam.DispatchRequest) string {
	accepts, known := imageInputFact(req)
	switch {
	case !known:
		return "unreported"
	case accepts:
		return "text,image"
	}
	return "text"
}

// Ollama's multimodal rejection is classified as modelImageInputUnsupported
// (http_error_classify.go). Gormlin sends images only when the model's facts
// were unknown or reported vision, and the two mean different things to the
// user: with unknown facts Ollama is the authority that just answered; with
// vision reported, the model's image support is broken in Ollama (an older
// daemon says "missing data required for image input" when the projector is
// missing). The second gets its own code so it is worded truthfully.
const (
	modelImageInputUnsupported      = "model_image_input_unsupported"
	modelImageInputFailedWithVision = "model_image_input_failed_vision_reported"
)

func imageRejectionCode(code string, req seam.DispatchRequest) string {
	if accepts, _ := imageInputFact(req); code == modelImageInputUnsupported && accepts {
		return modelImageInputFailedWithVision
	}
	return code
}

// ImageInputRejected reports that Ollama refused the request's images before
// generating anything. The message authority then retries the request once
// with every non-newest image as a placeholder (image_provider_rejection.go).
func (e *HTTPError) ImageInputRejected() bool {
	return e.ProviderErrorCode == modelImageInputUnsupported || e.ProviderErrorCode == modelImageInputFailedWithVision
}

// SupportsImageInputFor admits user images unless the exact retained model
// facts say the model takes none. Unknown support (show failed, an older
// daemon) is allowed: Ollama is then the authority, and its refusal is named
// (model_image_input_unsupported) rather than guessed here.
func (a *Adapter) SupportsImageInputFor(req seam.DispatchRequest) bool {
	accepts, known := imageInputFact(req)
	return accepts || !known
}

// SupportsImageInput is the model-agnostic form: an Ollama route carries
// images (the images array) for any model that accepts them. When a model's
// own facts decline images, Gormlin says the model does not accept them,
// not that the route cannot send them.
func (*Adapter) SupportsImageInput() bool { return true }

// DeliversToolResultImagesFor sends tool-result images as media only to a
// model Ollama reports as vision-capable. With unknown support a tool
// screenshot stays a verified text reference, so an automatic tool round never
// fails on an image the user did not attach.
func (a *Adapter) DeliversToolResultImagesFor(req seam.DispatchRequest) bool {
	accepts, _ := imageInputFact(req)
	return accepts
}

func (b *requestBuilder) toolResultContent(result seam.ToolResult) (string, []json.RawMessage, error) {
	var text []string
	var images []json.RawMessage
	for _, block := range result.Content.Blocks {
		if block.Type == seam.ContentBlockImage && b.toolResultImages {
			image, err := ollamaImageValue(block)
			if err != nil {
				return "", nil, err
			}
			images = append(images, image)
			continue
		}
		if rendered := provider.ToolBlockText(block, result.OriginalResult); rendered != "" {
			text = append(text, rendered)
		}
	}
	if supplement := provider.ToolResultSupplement(result.StructuredContent, result.Metadata, result.OriginalResult); supplement != "" {
		text = append(text, supplement)
	}
	return strings.Join(text, "\n"), images, nil
}

// imageBlock sends a user image when the model takes images. An assistant
// image is the model's own earlier output (another route's generated image),
// which Ollama cannot take back, so it becomes the shared text note.
func (b *requestBuilder) imageBlock(role string, block seam.ContentBlock, current *wireMessage) error {
	if role == "assistant" && block.ToolCall == nil && block.ToolResult == nil {
		current.Content += provider.GeneratedMediaNote(block)
		return nil
	}
	if role == "assistant" || block.ToolCall != nil || block.ToolResult != nil || !b.supportsImageInput {
		return fail("unsupported_image_input")
	}
	image, err := ollamaImageValue(block)
	if err != nil {
		return err
	}
	current.Images = append(current.Images, image)
	return nil
}

// DeliversAssistantImagesFor: assistant images are replayed as text notes.
func (*Adapter) DeliversAssistantImagesFor(seam.DispatchRequest) bool { return false }

func ollamaImageValue(block seam.ContentBlock) (json.RawMessage, error) {
	if !strings.HasPrefix(block.MediaType, "image/") || len(block.Data) == 0 {
		return nil, fail("invalid_image_input")
	}
	var hydrated struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}
	if json.Unmarshal(block.Data, &hydrated) != nil || hydrated.Encoding != "base64" || hydrated.Data == "" {
		return nil, fail("image_not_hydrated")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(hydrated.Data)
	if err != nil || len(decoded) == 0 {
		return nil, fail("invalid_image_encoding")
	}
	value, err := json.Marshal(hydrated.Data)
	if err != nil {
		return nil, fail("invalid_image_encoding")
	}
	return value, nil
}

func hasMediaMetadata(block seam.ContentBlock) bool {
	return block.URI != "" || block.MediaType != "" || block.Filename != "" || block.Size != 0
}
