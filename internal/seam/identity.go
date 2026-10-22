package seam

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// OpaqueID is one identity coordinate from identity-coordinates.v1.md. It is a
// coordinate, not a display label: nothing may parse meaning out of it, and no
// authority may derive one from map order, provider response order, or
// credential values (identity-coordinates.v1.md:24).
type OpaqueID string

// CredentialReferenceID names a credential-reference record owned by
// CredentialReferenceAuthority. It is a reference, never credential material,
// and it is the only credential coordinate permitted in a catalog, a log, an
// error, or a receipt (provider-credential-reference-ownership.v1.md:29-31).
type CredentialReferenceID string

// StandingAgentID is the F01 standing_agent_id for the standing main.
//
// "agent:prime:main" is the historical name: campaigns.v1.json:203 (campaign
// M01 exit state) requires that "Bound operator, standing agents, and
// `agent:prime:main` resolve durably and independently from provider
// sessions". F01 adopts that exact string as its standing_agent_id so M01
// inherits the identity instead of renaming a live one later.
//
// Per identity-coordinates.v1.md:31 this identity is stable across
// provider/account/route changes and changes only on explicit standing-agent
// replacement. It is not a provider session or account identity.
const StandingAgentID OpaqueID = "agent:prime:main"

// FirstMessageGeneration is the message_generation a new message identity
// starts at; it increments only for an explicit retry/resumption generation
// (wire-contract.v1.md:41, identity-coordinates.v1.md:35).
const FirstMessageGeneration = 1

// opaqueIDEntropyBytes is the width of a minted OpaqueID: 128 bits, rendered
// as 32 lowercase hex characters.
const opaqueIDEntropyBytes = 16

// NewOpaqueID mints a fresh opaque identity from the system CSPRNG.
//
// This is the one piece of behavior in this package. Its only input is
// crypto/rand, which is what makes the identity-coordinates.v1.md:24 rule
// mechanically true: a minted ID cannot encode map order, provider response
// order, or credential material because none of those are read here.
//
// crypto/rand.Read is documented never to fail on a working system; the panic
// below exists so a broken entropy source becomes a loud stop instead of a
// predictable or empty identity silently entering a durable receipt.
func NewOpaqueID() OpaqueID {
	var b [opaqueIDEntropyBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("seam: system entropy source unavailable while minting an opaque ID: %v", err))
	}
	return OpaqueID(hex.EncodeToString(b[:]))
}

// ExecutionMode is the provider behavior mode. It is explicit per command and
// is never inferred from account or transport (identity-coordinates.v1.md:41).
type ExecutionMode string

const (
	// ExecutionModeOrdinary is the mode bound to the selected Anthropic
	// subscription messages route.
	ExecutionModeOrdinary ExecutionMode = "ordinary"
	// ExecutionModeNativeAgent is the mode bound to the selected Codex
	// app-server route.
	ExecutionModeNativeAgent ExecutionMode = "native_agent"
)

// Valid reports whether m is one of the two modes the wire contract defines.
// An unknown mode is a validation failure for the caller to type, not a value
// this package repairs.
func (m ExecutionMode) Valid() bool {
	return m == ExecutionModeOrdinary || m == ExecutionModeNativeAgent
}

// BindingCoordinate is the exact account/route/model coordinate that
// wire-contract.v1.md requires in selected_binding (line 62), actual_binding
// (line 103), and the receipt's intended_binding/actual_binding (lines
// 121-122). A dispatch names all of it before transport
// (provider-account-route-contract.v1.md:17).
//
// route_generation belongs to route_instance_id and is carried here so a
// receipt records the generation that was actually used; route replacement
// mints a new generation and never mutates an earlier receipt
// (identity-coordinates.v1.md:38, 57).
type BindingCoordinate struct {
	ModelBindingID  OpaqueID      `json:"model_binding_id"`
	AccountID       OpaqueID      `json:"account_id"`
	RouteInstanceID OpaqueID      `json:"route_instance_id"`
	RouteTypeID     OpaqueID      `json:"route_type_id"`
	RouteGeneration int           `json:"route_generation"`
	VendorModelID   string        `json:"vendor_model_id"`
	ExecutionMode   ExecutionMode `json:"execution_mode"`
}

// BindingIntent is the semantic provider identity a page observed when it
// selected a binding. It deliberately omits route_generation: replacing a
// route may refresh that generation while retaining the same account, route,
// model, and mode.
type BindingIntent struct {
	ModelBindingID  OpaqueID      `json:"model_binding_id"`
	AccountID       OpaqueID      `json:"account_id"`
	RouteInstanceID OpaqueID      `json:"route_instance_id"`
	RouteTypeID     OpaqueID      `json:"route_type_id"`
	VendorModelID   string        `json:"vendor_model_id"`
	ExecutionMode   ExecutionMode `json:"execution_mode"`
	BillingLaneID   OpaqueID      `json:"billing_lane_id"`
}

func (i BindingIntent) Complete() bool {
	return i.ModelBindingID != "" && i.AccountID != "" && i.RouteInstanceID != "" &&
		i.RouteTypeID != "" && i.VendorModelID != "" && i.ExecutionMode.Valid() && i.BillingLaneID != ""
}

func (i BindingIntent) Matches(binding BindingCoordinate) bool {
	return i.Complete() && i.ModelBindingID == binding.ModelBindingID &&
		i.AccountID == binding.AccountID && i.RouteInstanceID == binding.RouteInstanceID &&
		i.RouteTypeID == binding.RouteTypeID && i.VendorModelID == binding.VendorModelID &&
		i.ExecutionMode == binding.ExecutionMode
}

// Intent returns the coordinate-only portion of a binding intent. Binding
// coordinates do not carry billing-lane identity; callers must fill
// BindingIntent.BillingLaneID from the same captured provider metadata before
// using the result as GUI admission intent.
func (b BindingCoordinate) Intent() BindingIntent {
	return BindingIntent{ModelBindingID: b.ModelBindingID, AccountID: b.AccountID,
		RouteInstanceID: b.RouteInstanceID, RouteTypeID: b.RouteTypeID,
		VendorModelID: b.VendorModelID, ExecutionMode: b.ExecutionMode}
}

// Coordinates is the full coordinate tuple of identity-coordinates.v1.md:9-22,
// in the order that document lists it. Every dispatch, stream event, result,
// and durable receipt carries it.
//
// BindingCoordinate is embedded, not nested: encoding/json inlines an
// anonymous embedded struct, so the tuple marshals flat with exactly the
// fourteen contract field names and no extra nesting level.
type Coordinates struct {
	StandingAgentID    OpaqueID `json:"standing_agent_id"`
	ConversationID     OpaqueID `json:"conversation_id"`
	ConversationHeadID OpaqueID `json:"conversation_head_id"`
	MessageID          OpaqueID `json:"message_id"`
	MessageGeneration  int      `json:"message_generation"`

	BindingCoordinate

	OperationID OpaqueID `json:"operation_id"`
	TraceID     OpaqueID `json:"trace_id"`
}
