package seam

import (
	"context"
	"time"
)

// Source models is the additive command that lists a provider's models for a
// credential this machine already has, so nobody types a model ID. The host
// resolves the credential itself and the value never reaches the reply, a log,
// a receipt, or durable storage. Enrolled route inventory is retained with an
// observation ID for v2 send admission; no binding or selection is created.
const SourceModelsSchema = "gormlin.source-models.v1"

// SourceModelsDeadline bounds the whole command, including credential
// resolution and the one provider listing request.
const SourceModelsDeadline = 20 * time.Second

// SourceModelsCause is the closed cause vocabulary. It is always set when
// InventoryObserved is false and never set when it is true.
type SourceModelsCause string

const (
	SourceModelsCauseCredentialAbsent     SourceModelsCause = "credential-absent"
	SourceModelsCauseCredentialUnreadable SourceModelsCause = "credential-unreadable"
	SourceModelsCauseCredentialRejected   SourceModelsCause = "credential-rejected"
	SourceModelsCauseProviderUnavailable  SourceModelsCause = "provider-unavailable"
	SourceModelsCauseInventoryInvalid     SourceModelsCause = "inventory-invalid"
	SourceModelsCauseUnsupported          SourceModelsCause = "unsupported"
)

// SourceModelsServedFrom says an answer was reused rather than freshly listed.
type SourceModelsServedFrom string

const (
	SourceModelsServedRetained  SourceModelsServedFrom = "retained"
	SourceModelsServedCoalesced SourceModelsServedFrom = "coalesced"
)

// SourceModelsRequest names ONE source, in exactly one of two forms.
//
// The DISCOVERY form names one row of a CredentialDiscoverySnapshot and nothing
// else: EnvName and Endpoint are echoed exactly as discovery reported them, the
// host re-derives the candidate, and anything it cannot match is refused with
// SourceModelsCauseUnsupported.
//
// The ACCOUNT form names one already enrolled account by AccountID and may
// name its exact RouteInstanceID. A single enabled route can still be resolved
// from account alone; several enabled routes require the explicit route ID.
// The host resolves credential source from the configuration authority — the
// page never states a provider, path, endpoint, variable name or credential.
// This form exists
// because an enrolled account is not a discovery row: Admin holds an account_id,
// not a source_id, and answering "what models does this account have?" with an
// unsupported-shaped refusal was the 2026-09-22 15:45 failure.
//
// Exactly one form per request. AccountID together with any discovery
// coordinate is refused, and so is a request that names neither.
//
// StartWindows (account form only) asks the reply to say, per listed model,
// whether the conversation "Open Gormlin" opens fits it (SourceModelStartWindow).
// First run asks it to choose the model it preselects; nothing else pays for it.
type SourceModelsRequest struct {
	CommandID       OpaqueID                 `json:"command_id"`
	Force           bool                     `json:"force,omitempty"`
	SourceID        string                   `json:"source_id,omitempty"`
	Provider        CredentialSourceProvider `json:"provider,omitempty"`
	Kind            CredentialSourceKind     `json:"kind,omitempty"`
	EnvName         string                   `json:"env_name,omitempty"`
	Endpoint        string                   `json:"endpoint,omitempty"`
	AccountID       string                   `json:"account_id,omitempty"`
	RouteInstanceID string                   `json:"route_instance_id,omitempty"`
	StartWindows    bool                     `json:"start_windows,omitempty"`
}

// SourceModelsAccountForm reports whether this request names an enrolled
// account rather than a discovery row. It is the single discriminator: the
// bridge, the host and the page all ask this one question.
func (r SourceModelsRequest) SourceModelsAccountForm() bool { return r.AccountID != "" }

// SourceModelsAccountSourceID is the reply's SourceID for the account form. It
// names the enrolled account that was listed and is deliberately NOT a
// credential-discovery source id: no discovery row is claimed or re-derived.
func SourceModelsAccountSourceID(accountID string) string { return "account:" + accountID }

// ValidForm reports whether exactly one form is stated, with that form's own
// required coordinates present. It performs no I/O and reads no credential.
func (r SourceModelsRequest) ValidForm() bool {
	if r.CommandID == "" {
		return false
	}
	if r.SourceModelsAccountForm() {
		return r.SourceID == "" && r.Provider == "" && r.Kind == "" && r.EnvName == "" && r.Endpoint == ""
	}
	return !r.Force && !r.StartWindows && r.RouteInstanceID == "" && r.SourceID != "" && r.Provider != "" && r.Kind != ""
}

// SourceModelsReply is secret-free. InventoryObserved true with an empty Models
// slice is an observed empty inventory; false always carries CauseType and an
// empty slice. A partial or short-paginated listing is never returned as an
// authoritative inventory. A returned model is a candidate to pick, not a
// verified credential, a selection, or a binding.
//
// For the account form AccountID echoes the listed account, SourceID is
// SourceModelsAccountSourceID(AccountID), and RouteTypeID is the registered
// route type the host resolved and listed through — a machine fact the page
// displays instead of deriving. The default model, when the source names one,
// is the first element of Models.
type SourceModelsReply struct {
	SchemaVersion         string            `json:"schema_version"`
	CommandID             OpaqueID          `json:"command_id"`
	SourceID              string            `json:"source_id"`
	AccountID             string            `json:"account_id,omitempty"`
	RouteTypeID           string            `json:"route_type_id,omitempty"`
	RouteInstanceID       string            `json:"route_instance_id,omitempty"`
	RouteGeneration       int               `json:"route_generation,omitempty"`
	ConfigRevision        uint64            `json:"config_revision,omitempty"`
	CredentialReferenceID string            `json:"credential_reference_id,omitempty"`
	CredentialGeneration  int64             `json:"credential_generation,omitempty"`
	ObservationID         OpaqueID          `json:"observation_id,omitempty"`
	ObservedAt            string            `json:"observed_at"`
	Models                []ProviderModel   `json:"models"`
	InventoryObserved     bool              `json:"inventory_observed"`
	CauseType             SourceModelsCause `json:"cause_type,omitempty"`
	// CauseDetail is the host's fixed, lower-case cause token for a failed
	// enrolled-route listing (provider_http_429, refresh_timeout, route_busy,
	// credential_rejected, ...). It refines CauseType for display and is never
	// provider text or credential material. Empty when no finer cause is known.
	CauseDetail string `json:"cause_detail,omitempty"`
	// ServedFrom is set when the command coalesces with an in-flight listing or
	// reuses an inventory inside its retention interval.
	ServedFrom SourceModelsServedFrom `json:"served_from,omitempty"`
	// Age is a compact duration (for example "42s") for a retained observation.
	Age string `json:"age,omitempty"`
	// StartWindows answers a request's StartWindows, one row per listed model
	// that can be chosen, in Models order. Absent when not asked for, when the
	// inventory was not observed, or when no answer could be made.
	StartWindows []SourceModelStartWindow `json:"start_windows,omitempty"`
}

// SourceModels lists or reuses an enrolled-route inventory. The host may serve
// the retained result inside its minimum interval; discovered-source reads
// remain stateless.
type SourceModels interface {
	List(context.Context, SourceModelsRequest) (SourceModelsReply, error)
}
