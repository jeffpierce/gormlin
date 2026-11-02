package seam

import (
	"context"
	"strings"
	"time"
)

// ProviderModelDiscoverer is an optional capability of an activated adapter.
// The caller holds the exact runtime lease for the entire observation, passes
// its captured credential, and owns timestamps, persistence and stale-state
// classification. Listing never creates a binding or changes a selected model.
type ProviderModelDiscoverer interface {
	DiscoverModels(context.Context, CredentialHandle) (ProviderModelList, error)
}

// ProviderModelList is bounded vendor data, not instructions or readiness proof.
// Empty models with no error means an observed empty inventory. A failed or
// partially paginated request returns an error, never an authoritative empty list.
type ProviderModelList struct {
	Models            []ProviderModel `json:"models"`
	ProviderRequestID string          `json:"provider_request_id,omitempty"`
}

type ProviderModel struct {
	Capabilities      *ModelCapabilities `json:"capabilities,omitempty"`
	Line              string             `json:"line,omitempty"`
	ReleasedAt        *time.Time         `json:"released_at,omitempty"`
	CreatedAt         *time.Time         `json:"created_at,omitempty"`
	Lifecycle         string             `json:"lifecycle,omitempty"`
	ID                string             `json:"id"`
	DisplayName       string             `json:"display_name,omitempty"`
	Methods           []string           `json:"methods,omitempty"`
	InputTokenLimit   *int64             `json:"input_token_limit,omitempty"`
	OutputTokenLimit  *int64             `json:"output_token_limit,omitempty"`
	Digest            string             `json:"digest,omitempty"`
	RemoteModel       string             `json:"remote_model,omitempty"`
	RemoteHost        string             `json:"remote_host,omitempty"`
	UnavailableReason string             `json:"unavailable_reason,omitempty"`
	// ListedPrice is set only when the host's listing stated a rate.
	ListedPrice *ModelListedPrice `json:"listed_price,omitempty"`
}

// ProviderModelUnavailableGeminiRetired is a Gormlin observation written after
// Gemini returns HTTP 404 saying the model is no longer available. It is
// credential scoped by the enclosing route inventory and survives listings.
const ProviderModelUnavailableGeminiRetired = "gormlin: gemini_model_retired_http_404"

// A listing marks a model that cannot serve a chat turn with one of these
// UnavailableReason codes. The row stays in the inventory (Admin shows it with
// its reason). This send-derived Gormlin marker also stays in the inventory,
// but the Chat picker shows it disabled because a later listing cannot prove
// that the credential can send it. The frontend reads these reason codes.
const (
	ChatUnsupportedOllama       = "ollama: chat_completion_unsupported"
	ChatUnsupportedOpenAIPrefix = "openai: chat_unsupported_"
)

// ChatUnsupported reports whether the listing marked this model unable to chat.
func (m ProviderModel) ChatUnsupported() bool {
	return m.UnavailableReason == ChatUnsupportedOllama ||
		strings.HasPrefix(m.UnavailableReason, ChatUnsupportedOpenAIPrefix)
}

const ProviderModelLimit = 4096
