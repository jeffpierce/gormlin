package seam

import (
	"context"
	"encoding/json"
)

const OnboardingAPIKeySchema = "gormlin.onboarding.api-key.v1"

type APIKeyProvider string

const (
	APIKeyProviderOpenAI    APIKeyProvider = "openai"
	APIKeyProviderAnthropic APIKeyProvider = "anthropic"
	APIKeyProviderGemini    APIKeyProvider = "gemini"
	// APIKeyProviderOllama is the 2026-09-21 widening: the Ollama cloud relay,
	// verified with a bounded GET of /api/tags against https://ollama.com using
	// Authorization: Bearer. Route RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP. It is
	// unrelated to the loopback daemon's separate pre-enrollment check.
	APIKeyProviderOllama APIKeyProvider = "ollama"
	// APIKeyProviderAnthropicSubscriptionToken is the 2026-09-21 widening: a
	// value the operator produced with `claude setup-token`. It verifies with a
	// bounded GET of /v1/models against https://api.anthropic.com using the same
	// headers the subscription route already sends (Authorization: Bearer,
	// anthropic-version, anthropic-beta). Its credential class is
	// AuthClassSubscriptionOAuth, not AuthClassAPIKey, and it activates
	// RT-ANTHROPIC-SUBSCRIPTION-MESSAGES in ExecutionModeOrdinary.
	APIKeyProviderAnthropicSubscriptionToken APIKeyProvider = "anthropic-subscription-token"
	// APIKeyProviderOpenAICompat registers any OpenAI-format host
	// (RT-OPENAI-COMPAT-HTTP). Unlike the fixed-origin providers it carries a
	// Compat block naming the base URL, display name and price source.
	APIKeyProviderOpenAICompat APIKeyProvider = "openai-compat"
)

// apiKeyProviders is the closed set of providers that take an API key.
var apiKeyProviders = []APIKeyProvider{APIKeyProviderOpenAI, APIKeyProviderAnthropic,
	APIKeyProviderGemini, APIKeyProviderOllama, APIKeyProviderAnthropicSubscriptionToken, APIKeyProviderOpenAICompat}

// Valid reports whether p is a registered provider.
func (p APIKeyProvider) Valid() bool {
	for _, known := range apiKeyProviders {
		if p == known {
			return true
		}
	}
	return false
}

// SubscriptionToken reports whether p carries a subscription credential rather
// than an API key. Its reference is AuthClassSubscriptionOAuth and it may not
// qualify an API route.
func (p APIKeyProvider) SubscriptionToken() bool {
	return p == APIKeyProviderAnthropicSubscriptionToken
}

// AllAPIKeyProviders returns the closed provider set in contract order.
func AllAPIKeyProviders() []APIKeyProvider {
	out := make([]APIKeyProvider, len(apiKeyProviders))
	copy(out, apiKeyProviders)
	return out
}

// APIKeyConnectCommand is the wire shape of one selected enrollment intent as
// the page sends it, secret included. The host decodes it as
// APIKeyConnectRequest, which has the same fields but never re-encodes the
// secret.
type APIKeyConnectCommand struct {
	Action                string         `json:"action"`
	CommandID             OpaqueID       `json:"command_id"`
	Provider              APIKeyProvider `json:"provider"`
	AccountID             string         `json:"account_id"`
	AccountLabel          string         `json:"account_label"`
	AccountPurpose        string         `json:"account_purpose"`
	BillingLaneID         string         `json:"billing_lane_id"`
	BillingLaneLabel      string         `json:"billing_lane_label"`
	RouteInstanceID       string         `json:"route_instance_id"`
	RouteLabel            string         `json:"route_label"`
	CredentialSourceID    string         `json:"credential_source_id"`
	CredentialReferenceID string         `json:"credential_reference_id"`
	Secret                string         `json:"secret"`
	// Compat is required for provider openai-compat and refused for every other.
	Compat *CompatConnect `json:"compat,omitempty"`
}

// APIKeyConnectRequest carries one selected enrollment intent. Secret is accepted
// only at the trusted boundary and excluded from persistence and formatting.
type APIKeyConnectRequest APIKeyConnectCommand

// CompatConnect is the non-secret registration of one OpenAI-format host.
type CompatConnect struct {
	BaseURL     string         `json:"base_url"`
	HostKind    CompatHostKind `json:"host_kind"`
	DisplayName string         `json:"display_name"`
	// PriceSource is listing, operator or unpriced.
	PriceSource CompatPriceSource `json:"price_source"`
	// OperatorInputPerMillion and OperatorOutputPerMillion are decimal USD
	// strings, required exactly when PriceSource is operator.
	OperatorInputPerMillion  string `json:"operator_input_per_million,omitempty"`
	OperatorOutputPerMillion string `json:"operator_output_per_million,omitempty"`
	// OperatorCachedInputPerMillion is optional beside them.
	OperatorCachedInputPerMillion string `json:"operator_cached_input_per_million,omitempty"`
}

func (r APIKeyConnectRequest) MarshalJSON() ([]byte, error) {
	type plain APIKeyConnectRequest
	r.Secret = ""
	return json.Marshal(struct {
		plain
		Secret *string `json:"secret,omitempty"`
	}{plain(r), nil})
}
func (r APIKeyConnectRequest) String() string   { return "seam.APIKeyConnectRequest{redacted}" }
func (r APIKeyConnectRequest) GoString() string { return r.String() }

// APIKeyReplyStatus is the outcome of one connect.
type APIKeyReplyStatus string

const (
	APIKeyConnected APIKeyReplyStatus = "connected"
	APIKeyFailed    APIKeyReplyStatus = "failed"
)

type APIKeyConnectReply struct {
	SchemaVersion         string            `json:"schema_version"`
	CommandID             OpaqueID          `json:"command_id"`
	ReceiptID             OpaqueID          `json:"receipt_id,omitempty"`
	ResultingRevision     uint64            `json:"resulting_revision,omitempty"`
	AccountID             string            `json:"account_id"`
	BillingLaneID         string            `json:"billing_lane_id"`
	RouteInstanceID       string            `json:"route_instance_id"`
	CredentialReferenceID string            `json:"credential_reference_id"`
	CredentialSourceID    string            `json:"credential_source_id"`
	Provider              APIKeyProvider    `json:"provider"`
	RouteTypeID           string            `json:"route_type_id"`
	Models                []ProviderModel   `json:"models"`
	InventoryObserved     bool              `json:"inventory_observed"`
	Status                APIKeyReplyStatus `json:"status"`
	Cause                 string            `json:"cause,omitempty"`
}

// APIKeyInventory is an advisory, process-local observation, not qualification.
type APIKeyInventory struct {
	Models       []ProviderModel
	Observed     bool
	Cause        string
	AuthRejected bool
}
type APIKeyModelLister func(context.Context) (APIKeyInventory, error)
type APIKeyConnector struct {
	Connect func(context.Context, APIKeyConnectRequest, []byte, APIKeyModelLister) (APIKeyConnectReply, error)
	Track   func(OpaqueID) (context.Context, func())
	Cancel  func(context.Context, OpaqueID) (ConnectionCancelReply, error)
	Close   func()
}
type OnboardingAPIKey interface {
	Connect(context.Context, APIKeyConnectRequest) (APIKeyConnectReply, error)
	Track(OpaqueID) (context.Context, func())
	Cancel(context.Context, OpaqueID) (ConnectionCancelReply, error)
	Close()
}
