package seam

import "time"

type ProviderReadiness string

const (
	ProviderReadinessReady          ProviderReadiness = "ready"
	ProviderReadinessNeedsAttention ProviderReadiness = "needs_attention"
	ProviderReadinessNotChecked     ProviderReadiness = "not_checked"
)

type ProviderCredentialEvidence string

const (
	ProviderCredentialResolved ProviderCredentialEvidence = "resolved"
	ProviderCredentialMissing  ProviderCredentialEvidence = "missing"
	ProviderCredentialFailed   ProviderCredentialEvidence = "failed"
)

type ProviderReadinessEvidence struct {
	Credential        ProviderCredentialEvidence `json:"credential"`
	LastListingAt     *time.Time                 `json:"last_listing_at,omitempty"`
	LastListingOK     *bool                      `json:"last_listing_ok,omitempty"`
	LastListingModels *int                       `json:"last_listing_model_count,omitempty"`
	LastReplyAt       *time.Time                 `json:"last_reply_at,omitempty"`
	LastReplyOK       *bool                      `json:"last_reply_ok,omitempty"`
}
