package seam

import "context"

// Model-output media contract. A model-produced image (an OpenAI Responses
// hosted image_generation call, an image-output Gemini model's inline data, a
// Codex app-server imageGeneration item) becomes an immutable host object
// referenced from an assistant image block in the durable transcript:
//
//   - The adapter decodes the provider's bytes and hands them to
//     DispatchRequest.ModelMedia. It never persists them itself and never puts
//     them in a stream event, a usage fact, or a log line.
//   - The host store bounds the size, checks the bytes really are an image of a
//     supported type (the bytes win over the declared type), publishes them to
//     the object store, logs one receipt (object URI, bytes, type, dimensions,
//     route, model, provider item; never bytes or prompts), and returns the
//     canonical block: Type image, URI, MediaType, Size, Filename, Generated.
//   - The adapter emits that block on a content.delta event (the live
//     transcript shows it at once) and keeps it in its AssistantContent, so
//     the working-turn journal and later history replay carry it in order.
//   - A generation the provider reported as failed, or one the host could not
//     store, is the same block with Generated.Failure and no URI: a named row
//     in the transcript, never a silently missing image.
//
// Adapters replay such blocks as image input to any model whose recorded
// capabilities take images, whatever model, account or route made them
// (provider.GeneratedImageGate; Jeff, 2026-12-01): each adapter's user-side
// image form after the assistant turn, never between a tool call and its
// result. Gemini also sends its own binding's signed image back as model-role
// inlineData with the original thoughtSignature. A failed generation, a model
// that takes no images or whose support is unknown, or bytes that cannot be
// read get a short text note (provider.GeneratedMediaNote). An adapter names
// the blocks it sends back with the optional
// DeliversAssistantImage(DispatchRequest, ContentBlock) capability, so the
// host reads and budgets exactly those objects; a history image whose object
// cannot be read becomes the note and never refuses the turn.
//
// Provider-internal media is not model output: a Gemini 3 "thought image"
// (an interim image drawn while reasoning) is counted and skipped.

// Tools that produce model-output media.
const (
	GeneratedToolOpenAIImageGeneration = "openai.image_generation"
	GeneratedToolGeminiInlineData      = "gemini.inline_data"
	GeneratedToolCodexImageGeneration  = "codex.image_generation"
)

// MaxGeneratedImageBytes bounds one model-produced image's decoded bytes.
const MaxGeneratedImageBytes int64 = 24 << 20

// MaxGeneratedPromptBytes bounds the revised prompt kept as provenance/alt text.
const MaxGeneratedPromptBytes = 4000

// GeneratedMedia is the durable provenance of model-produced media.
type GeneratedMedia struct {
	// Tool names the producing mechanism (GeneratedTool* above).
	Tool string `json:"tool"`
	// SourceOperationID identifies the operation that returned this reference
	// through a subagent result. It is absent from the original assistant turn.
	SourceOperationID OpaqueID `json:"source_operation_id,omitempty"`
	// RouteTypeID and Model are the accepted route and the chat model that
	// answered. Generator is the separate image model when there is one
	// (OpenAI's hosted tool runs gpt-image-*); empty when the chat model drew it.
	// AccountID is the account (payer) whose request produced it; a route
	// replays provider-bound media only to the same account.
	RouteTypeID OpaqueID `json:"route_type_id"`
	AccountID   OpaqueID `json:"account_id,omitempty"`
	Model       string   `json:"model"`
	Generator   string   `json:"generator,omitempty"`
	// RevisedPrompt is the prompt the provider says it actually drew from,
	// bounded; it is the image's alt text. It is transcript content, never logged.
	RevisedPrompt string `json:"revised_prompt,omitempty"`
	// Size, Quality and Background are what the provider reported it used.
	Size       string `json:"size,omitempty"`
	Quality    string `json:"quality,omitempty"`
	Background string `json:"background,omitempty"`
	// Width and Height are measured from the stored bytes.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Failure is set, with no URI on the block, when no image was stored.
	Failure *GeneratedMediaFailure `json:"failure,omitempty"`
}

// GeneratedMediaFailure names why a model-produced image is not in the store.
type GeneratedMediaFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// GeneratedImage is one decoded image on its way to the host store.
type GeneratedImage struct {
	Data           []byte
	MediaType      string
	ProviderItemID string
	Media          GeneratedMedia
}

// ModelMediaStore is the host side of the contract, supplied per dispatch.
// StoreGeneratedImage returns the canonical block, or an error after logging
// why; the adapter then records the failure with FailedGeneratedImage so the
// transcript names it. FailedGeneratedImage also covers provider-reported
// failures. Both are safe to call from the adapter's dispatch goroutine.
type ModelMediaStore interface {
	StoreGeneratedImage(context.Context, GeneratedImage) (ContentBlock, error)
	FailedGeneratedImage(ctx context.Context, providerItemID string, media GeneratedMedia, code, message string) ContentBlock
}

// GeneratedMediaError is the store's named refusal. Code is a bounded machine
// code (empty_image, image_too_large, not_an_image, media_store_unavailable,
// object_store_failed); Message is the operator-facing sentence.
type GeneratedMediaError struct {
	Code    string
	Message string
}

func (e *GeneratedMediaError) Error() string { return e.Message }

// GeneratedWithoutObject reports a model-media block that carries no stored
// object (a named failure). Hydration, replay and delivery skip its payload.
func (b ContentBlock) GeneratedWithoutObject() bool {
	return b.Generated != nil && b.URI == ""
}

// OutputImageState is whether the model on this dispatch can make images.
type OutputImageState string

const (
	// OutputImagesAvailable: images the model produces reach the user.
	OutputImagesAvailable OutputImageState = "available"
	// OutputImagesOffForAccount: the route could, but the account has not
	// opted in (Admin > Providers).
	OutputImagesOffForAccount OutputImageState = "off_for_account"
	// OutputImagesModelUnsupported: this model on this route cannot.
	OutputImagesModelUnsupported OutputImageState = "model_unsupported"
	// OutputImagesRouteUnsupported: this route has no image output at all.
	OutputImagesRouteUnsupported OutputImageState = "route_unsupported"
	// OutputImagesNative: a native harness owns its tools and instructions.
	OutputImagesNative OutputImageState = "native"
)

// OutputMediaCapability is an adapter's answer for one dispatch. Reason is a
// bounded machine code for logs; Generator names the image model offered.
type OutputMediaCapability struct {
	Images    OutputImageState
	Reason    string
	Generator string
}

// OutputMediaReporter is the optional adapter capability the host reads before
// each dispatch. An adapter that does not declare it is route_unsupported.
type OutputMediaReporter interface {
	OutputMediaFor(DispatchRequest) OutputMediaCapability
}
