package seam

import (
	"reflect"
	"time"
)

// RouteModelIntent is the operator's next-message choice. These are expected
// facts, not authority: admission resolves the selected account, route, payer,
// and mode against current configuration and leases the current credential
// generation before effect. A picker generation is only an observation.
// Listing provenance is not a send gate; a credential-scoped provider refusal
// may disable its exact model in the picker, while host admission remains the
// send authority.
// A binding ID has no place in a new route-model choice.
type RouteModelIntent struct {
	AccountID             OpaqueID              `json:"account_id"`
	RouteInstanceID       OpaqueID              `json:"route_instance_id"`
	RouteTypeID           OpaqueID              `json:"route_type_id"`
	RouteGeneration       int                   `json:"route_generation"`
	CredentialReference   CredentialReferenceID `json:"credential_reference_id"`
	CredentialGeneration  int64                 `json:"credential_generation"`
	ConfigurationRevision uint64                `json:"configuration_revision"`
	BillingLaneID         OpaqueID              `json:"billing_lane_id"`
	VendorModelID         string                `json:"vendor_model_id"`
	ExecutionMode         ExecutionMode         `json:"execution_mode"`
	ObservationID         OpaqueID              `json:"observation_id"`
	// ExplicitUnverified is the operator's named escape hatch after a failed
	// listing. The model ID is still explicit and never guessed by the host.
	ExplicitUnverified bool `json:"explicit_unverified,omitempty"`
	// PoolID makes this value a reference to a named route pool
	// (internal/routing) instead of one exact model. A pool reference carries no
	// other field; the host picks one member per accepted user message and the
	// frozen coordinate is always the member's exact route and model.
	// AutoPoolID is the one exception: Auto names no saved pool, so it carries
	// the account, route, credential reference, payer and mode it stays on
	// (never a model), and the host builds its members from that route's models.
	PoolID string `json:"pool_id,omitempty"`
}

// AutoPoolID is the pool reference of the chat model menu's Auto choice.
const AutoPoolID = "auto"

// IsPool reports whether this choice names a route pool.
func (r RouteModelIntent) IsPool() bool { return r.PoolID != "" }

// IsAutoPool reports whether this choice is Auto: one account route, models picked per message.
func (r RouteModelIntent) IsAutoPool() bool { return r.PoolID == AutoPoolID }

func (r RouteModelIntent) Complete() bool {
	return r.AccountID != "" && r.RouteInstanceID != "" && r.RouteTypeID != "" &&
		r.RouteGeneration > 0 && r.CredentialReference != "" && r.CredentialGeneration > 0 &&
		r.ConfigurationRevision > 0 && r.BillingLaneID != "" && r.VendorModelID != "" &&
		r.ExecutionMode.Valid()
}

// SelectionComplete checks only the operator-authored choice. Resource
// generations, configuration revisions and listing observations are captured
// by the host at send; they do not decide whether a preference can be saved.
func (r RouteModelIntent) SelectionComplete() bool {
	if r.IsAutoPool() {
		return r.VendorModelID == "" && r.accountRouteComplete()
	}
	if r.IsPool() {
		return r.AccountID == "" && r.RouteInstanceID == "" && r.VendorModelID == ""
	}
	return r.VendorModelID != "" && r.accountRouteComplete()
}

func (r RouteModelIntent) accountRouteComplete() bool {
	return r.AccountID != "" && r.RouteInstanceID != "" && r.RouteTypeID != "" &&
		r.CredentialReference != "" && r.BillingLaneID != "" && r.ExecutionMode.Valid()
}

// RouteModelCoordinate is the host-qualified coordinate frozen at acceptance.
type RouteModelObservationProvenance string

const (
	RouteModelObservationRetained    RouteModelObservationProvenance = "retained"
	RouteModelObservationUnavailable RouteModelObservationProvenance = "unavailable"
)

// ObservationAt records when the provider inventory was observed, separately
// from acceptance time. Unknown provenance is explicit: a provider request can
// still test a selected model when the inventory receipt is unavailable.
// Historical coordinates have no marker and a nonzero ObservationAt.
type RouteModelCoordinate struct {
	RouteModelIntent
	// Capabilities is a deep-copied optional observation for this selected model.
	// Its absence or a false support flag never makes the model unsendable.
	Capabilities          *ModelCapabilities              `json:"capabilities,omitempty"`
	ObservationAt         time.Time                       `json:"observation_at"`
	ObservationProvenance RouteModelObservationProvenance `json:"observation_provenance,omitempty"`
}

func (r RouteModelCoordinate) ProvenanceValid() bool {
	switch r.ObservationProvenance {
	case "", RouteModelObservationRetained:
		return !r.ObservationAt.IsZero()
	case RouteModelObservationUnavailable:
		return r.ObservationAt.IsZero()
	default:
		return false
	}
}

// BindingProjection supplies the existing provider adapter's model coordinate
// without inventing a model binding. New receipts also carry RouteModel so the
// empty ModelBindingID is never mistaken for a legacy binding identity.
func (r RouteModelCoordinate) BindingProjection() BindingCoordinate {
	return BindingCoordinate{AccountID: r.AccountID, RouteInstanceID: r.RouteInstanceID,
		RouteTypeID: r.RouteTypeID, RouteGeneration: r.RouteGeneration,
		VendorModelID: r.VendorModelID, ExecutionMode: r.ExecutionMode}
}

func CloneRouteModelCoordinate(value *RouteModelCoordinate) *RouteModelCoordinate {
	if value == nil {
		return nil
	}
	out := *value
	out.Capabilities = CloneModelCapabilities(value.Capabilities)
	return &out
}

// EqualRouteModelCoordinates compares values across JSON persistence and copy
// boundaries; capability pointers are never identity.
func EqualRouteModelCoordinates(a, b *RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	left, right := *a, *b
	left.Capabilities, right.Capabilities = nil, nil
	left.ObservationAt, right.ObservationAt = time.Time{}, time.Time{}
	return a.ObservationAt.Equal(b.ObservationAt) && left == right &&
		reflect.DeepEqual(CloneModelCapabilities(a.Capabilities), CloneModelCapabilities(b.Capabilities))
}
