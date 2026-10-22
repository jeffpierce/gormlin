package seam

// ProviderPartState is opaque continuation data attached to exactly one
// canonical assistant part. It is never a prompt, tool argument or diagnostic.
// The adapter preserves the part boundary, including an empty text part.
type ProviderPartState struct {
	Format     string                `json:"format"`
	Binding    BindingCoordinate     `json:"binding"`
	RouteModel *RouteModelCoordinate `json:"route_model,omitempty"`
	Signature  string                `json:"signature"`
}

const GeminiThoughtSignatureV1 = "gemini.thought-signature.v1"
const AnthropicThinkingSignatureV1 = "anthropic.thinking-signature.v1"
const AnthropicRedactedThinkingV1 = "anthropic.redacted-thinking.v1"
const OpenAIEncryptedReasoningV1 = "openai.encrypted-reasoning.v1"

// MaxProviderPartSignatureBytes admits a Gemini signature carried by one
// bounded media record. Other signature formats keep their narrower limits.
const MaxProviderPartSignatureBytes = 40 << 20

// CanonicalAssistantContentOwner forbids reconstructing continuation history
// from presentation deltas, including when a request is cancelled or fails.
// Those deltas remain visible evidence, but only AssistantContent can be replayed.
type CanonicalAssistantContentOwner interface {
	OwnsAssistantContent() bool
}

// Matches permits a new runtime generation of the same logical binding. Hot
// credential renewal must not erase history; changing account/route/model must
// not forward another binding's opaque continuation material.
func (p ProviderPartState) Matches(b BindingCoordinate) bool {
	a := p.Binding
	return (a.ModelBindingID == b.ModelBindingID || b.ModelBindingID == "") && a.AccountID == b.AccountID &&
		a.RouteInstanceID == b.RouteInstanceID && a.RouteTypeID == b.RouteTypeID &&
		a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode
}
