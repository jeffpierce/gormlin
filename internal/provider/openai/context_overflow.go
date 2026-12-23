package openai

import (
	"regexp"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI reports a context-window rejection with the closed code
// context_length_exceeded on both endpoints: as an HTTP 400 error object, as a
// Chat Completions stream error chunk, and as a Responses response.failed
// event (response.error.code; codex-rs codex-api/src/sse/responses_error.rs
// classifies the same code as ContextWindowExceeded). The message may state
// the numbers, as Chat Completions does:
//
//	"This model's maximum context length is 128000 tokens. However, your
//	 messages resulted in 130512 tokens. Please reduce the length of the messages."
//
// or not at all, as Responses does ("Your input exceeds the context window of
// this model. Please adjust your input and try again."). The other limit
// patterns are defensive: a number is used only when its phrase matches.
const contextLengthExceeded = "context_length_exceeded"

var (
	openAILimitPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)maximum context length is ([0-9][0-9,]*) tokens`),
		regexp.MustCompile(`(?i)configured limit of ([0-9][0-9,]*) tokens`),
		regexp.MustCompile(`(?i)context window of ([0-9][0-9,]*) tokens`),
	}
	openAIRequestedPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)you requested ([0-9][0-9,]*) tokens`),
		regexp.MustCompile(`(?i)resulted in ([0-9][0-9,]*) tokens`),
	}
)

// typedFor is typed() with the context-overflow classification applied.
func (f streamFailure) typedFor(req seam.DispatchRequest) seam.TypedError {
	if req.Binding.RouteTypeID == SubscriptionRouteType {
		switch f.Code {
		case "subscription_sharing_usage_limit_exceeded":
			t := f.typed()
			t.Code = seam.CodeRateLimited
			t.Retryability = seam.RetryNever
			t.Presentation = seam.PresentationUserAction
			t.Message = "ChatGPT plan usage limit reached for this app. Open ChatGPT Settings → Usage."
			return t
		case "subscription_sharing_usage_unavailable", "subscription_sharing_user_unavailable":
			t := f.typed()
			t.Retryability = seam.RetrySafeAfterBackoff
			return t
		}
	}
	if overflow, ok := ParseContextOverflow("openai", f.Code, f.Message); ok {
		return provider.ContextOverflowError(f.Source, "OpenAI", req.Binding.VendorModelID, overflow)
	}
	return f.typed()
}

// ParseContextOverflow recognizes only the documented Chat Completions / Responses
// error code. Only counts in known phrases leave the bounded message.
func ParseContextOverflow(adapter, code, message string) (seam.ContextOverflow, bool) {
	if code != contextLengthExceeded {
		return seam.ContextOverflow{}, false
	}
	overflow := seam.ContextOverflow{Provider: adapter, ProviderCode: contextLengthExceeded,
		LimitTokens:     provider.StatedTokens(message, openAILimitPatterns...),
		RequestedTokens: provider.StatedTokens(message, openAIRequestedPatterns...)}
	if overflow.LimitTokens != nil {
		overflow.LimitSource = seam.OverflowLimitFromError
	}
	return overflow, true
}
