// Package credentialauthority owns non-secret credential references, source
// grants, and durable generations. It is intentionally unconsumed until the
// ConfigAuthority and runtime joins pin the same immutable snapshot.
package credentialauthority

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	MaxLocatorBytes = 4 * 1024
	MaxReceiptBytes = 16 * 1024
	MaxFingerprint  = 64
	// MaxFingerprintInputBytes bounds adapter-provided identity material before
	// HMAC. MaxFingerprint remains the stored hex digest width.
	MaxFingerprintInputBytes = 1 << 20
)

type SourceOwnership string

const (
	OwnershipVendorObserver SourceOwnership = "vendor_observer"
	OwnershipDelegatedChild SourceOwnership = "delegated_child"
	OwnershipGormlinManaged SourceOwnership = "gormlin_managed"
)

type Locator struct {
	Kind                     string `json:"kind"`
	Path                     string `json:"path,omitempty"`
	EnvName                  string `json:"env_name,omitempty"`
	ExpectedChatGPTAccountID string `json:"expected_chatgpt_account_id,omitempty"`
}

type Grant = seam.CredentialGrant

type EnrollSourceRequest struct {
	CommandID      string
	ConfigRevision seam.ConfigRevision
	SourceID       string
	AccountID      string
	Kind           string
	Ownership      SourceOwnership
	Locator        Locator
}

type RegisterReferenceRequest struct {
	CommandID      string
	ConfigRevision seam.ConfigRevision
	ReferenceID    string
	AccountID      string
	SourceID       string
	Enabled        bool
	Grants         []Grant
}

type ResolveRequest struct {
	ReferenceID             string
	AccountID               string
	RouteInstanceID         string
	RouteTypeID             string
	Mode                    seam.ExecutionMode
	ExpectedCredentialClass string
	ConfigRevision          seam.ConfigRevision
	ExpectedGeneration      *int64
	HistoricalGeneration    *int64
}

type InvalidateRequest struct {
	CommandID      string
	ConfigRevision seam.ConfigRevision
	ReferenceID    string
	Reason         string
}

type ReplaceSourceRequest struct {
	CommandID      string
	ConfigRevision seam.ConfigRevision
	SourceID       string
	AccountID      string
	Kind           string
	Ownership      SourceOwnership
	Locator        Locator
}

type SourceRecord struct {
	SourceID  string
	AccountID string
	Kind      string
	Ownership SourceOwnership
	Revision  int64
	Enabled   bool
	Locator   Locator
}

type ObservedCredential struct {
	Handle                  seam.CredentialHandle
	EffectiveAuthClass      seam.AuthClass
	Outcome                 seam.CredentialOutcome
	ExpiresAt               *time.Time
	PrivateFingerprintInput []byte
	StableIdentity          bool
	MutationOwner           SourceOwnership
	Subject                 *ObservedSubject
}

func (ObservedCredential) String() string { return "credentialauthority.ObservedCredential{redacted}" }
func (ObservedCredential) GoString() string {
	return "credentialauthority.ObservedCredential{redacted}"
}
func (o ObservedCredential) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		EffectiveAuthClass seam.AuthClass         `json:"effective_auth_class"`
		Outcome            seam.CredentialOutcome `json:"outcome"`
		ExpiresAt          *time.Time             `json:"expires_at,omitempty"`
		StableIdentity     bool                   `json:"stable_identity"`
		MutationOwner      SourceOwnership        `json:"mutation_owner,omitempty"`
	}{o.EffectiveAuthClass, o.Outcome, o.ExpiresAt, o.StableIdentity, o.MutationOwner})
}

type SourceAdapter interface {
	Kind() string
	Resolve(context.Context, SourceRecord) (ObservedCredential, error)
}

// Receipt is the wire-owned credential resolution receipt (seam.HostCredentialResolverReceipt).
type Receipt = seam.HostCredentialResolverReceipt

type Resolved struct {
	Handle  seam.CredentialHandle
	HTTP    seam.HTTPCredentialHandle
	Process seam.ProcessCredentialHandle
	Receipt Receipt
}

func (Resolved) String() string   { return "credentialauthority.Resolved{redacted}" }
func (Resolved) GoString() string { return "credentialauthority.Resolved{redacted}" }
func (r Resolved) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Receipt    Receipt `json:"receipt"`
		HasHTTP    bool    `json:"has_http_handle"`
		HasProcess bool    `json:"has_process_handle"`
	}{r.Receipt, r.HTTP != nil, r.Process != nil})
}

type ConfigValidationRequest = seam.CredentialConfigValidationRequest

// ConfigValidator is injected by the trusted ConfigAuthority join. It runs
// before a mutation is applied and must be read-only/no-IO.
type ConfigValidator func(context.Context, ConfigValidationRequest) error
