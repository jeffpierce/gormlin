package openai

import (
	"context"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This file is the Chat Completions surface other OpenAI-format adapters
// (internal/provider/openaicompat) share. Nothing here changes how the OpenAI
// adapter itself behaves: every option's zero value is the OpenAI shape.

// ChatRequestOptions parameterises the Chat Completions request body.
type ChatRequestOptions struct {
	// Compat sends the plain Chat Completions shape to a non-OpenAI host: never
	// the Responses endpoint, no hosted image tool, and temperature is sent
	// whenever requested rather than dropped beside a reasoning effort.
	Compat bool
	// TokenLimitParam names the output-cap key; empty means max_completion_tokens.
	TokenLimitParam string
	// OmitStreamUsage leaves out stream_options.include_usage.
	OmitStreamUsage bool
	// Extra top-level body fields (for example provider routing preferences).
	Extra map[string]any
	// Log receives the per-request image record: user attachments and
	// tool-result images sent as user image parts, or tool-result images
	// withheld with their cause. Nil writes none.
	Log *slog.Logger
}

func (o ChatRequestOptions) tokenLimitParam() string {
	if o.TokenLimitParam == "" {
		return "max_completion_tokens"
	}
	return o.TokenLimitParam
}

// EncodeChatRequest builds the Chat Completions JSON body for req. It returns
// the same local refusals as the OpenAI adapter (invalid tool definition,
// unanswered tool call, bad parameter) before anything is sent.
func EncodeChatRequest(req seam.DispatchRequest, definitions func() []seam.ToolDefinition, opts ChatRequestOptions) ([]byte, error) {
	body, replay, err := encodeRequestWith(req, definitions, opts)
	if err == nil {
		logChatToolImages(context.Background(), opts.Log, req, replay.toolImages)
		replay.generated.Log(context.Background(), opts.Log, "openai_compat", req)
	}
	return body, err
}

// ModelReportsImageInput reports that the bound model's retained input
// modalities list "image". An unreported list is false.
func ModelReportsImageInput(req seam.DispatchRequest) bool {
	accepts, _ := modelImageInputFact(req)
	return accepts
}

// DeliversChatToolResultImages is the tool-result image rule for a Chat
// Completions host whose models are not known in advance: images go as user
// image parts only to a model the host reports as taking images, so an
// automatic tool round never fails on an image the user did not attach.
// Otherwise it logs the withheld images (model_no_vision or
// model_vision_unreported) and the authority sends their text references.
func DeliversChatToolResultImages(log *slog.Logger, req seam.DispatchRequest) bool {
	accepts, known := modelImageInputFact(req)
	if accepts {
		return true
	}
	cause := "model_no_vision"
	if !known {
		cause = "model_vision_unreported"
	}
	logToolResultImagesWithheld(context.Background(), log, req, cause)
	return false
}

// ChatUsage is the Chat Completions usage object.
type ChatUsage = usageWire

// ChatUsageView turns a usage object into the seam usage with the given source.
func ChatUsageView(value *ChatUsage, source string) (*seam.Usage, error) {
	usage, err := usageView(value)
	if usage != nil {
		usage.Source = source
	}
	return usage, err
}

// ObserveUsage reports a usage observation to the observer (nil-safe).
func ObserveUsage(ctx context.Context, observer seam.UsageObserver, usage *seam.Usage, requestID string, complete bool, reason, source string) error {
	return observeUsageSource(ctx, observer, usage, requestID, complete, reason, source)
}

// StreamFailure is a bounded error object read from a response or SSE event.
type StreamFailure = streamFailure

// ParseStreamFailure reads the bounded error fields out of an error body.
func ParseStreamFailure(source, event string, raw []byte) StreamFailure {
	return parseStreamFailure(source, event, raw)
}

// RejectionFields returns the provider's error code and parameter as bounded
// tokens ("" when unreported), never the message.
func RejectionFields(body io.Reader) (code, param string) {
	code, param = rejectionCategory(body)
	return reportedField(code), reportedField(param)
}

// ChatStopReason names a finish reason that is a provider stop, or "".
func ChatStopReason(finish string, refused bool) string { return chatStopReason(finish, refused) }

// NewStreamEvent and NewFailureEvent build the minimal stream events.
func NewStreamEvent(req seam.DispatchRequest, seq int64, kind seam.StreamEventType, delta *seam.Content, terminal bool) seam.StreamEvent {
	return event(req, seq, kind, delta, terminal)
}
func NewFailureEvent(req seam.DispatchRequest, seq int64, cause seam.UnderlyingCause) seam.StreamEvent {
	return failureEvent(req, seq, cause)
}

// BoundedRequestID, BoundedMessage and BoundedCode keep provider text safe.
func BoundedRequestID(v string) string { return boundedRequestID(v) }
func BoundedMessage(v string) string   { return boundedMessage(v) }
func BoundedCode(v string) string      { return boundedCode(v) }

// DecodeBounded reads one JSON document of at most 8 MiB.
func DecodeBounded(body io.Reader, target any) error { return decodeBounded(body, target) }

// JSONObject reports whether raw is a JSON object.
func JSONObject(raw []byte) bool { return jsonObject(raw) }
