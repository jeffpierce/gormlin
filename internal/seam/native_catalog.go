package seam

import (
	"context"
	"time"
)

const (
	SchemaNativeCatalog = "gormlin.conversation.native_catalog.v1"
	SchemaNativeRefresh = "gormlin.conversation.native_refresh.v1"
)

const CodeNativeCatalogStale Code = "ERR-NATIVE-CATALOG-STALE"
const CodeNativeCatalogUnavailable Code = "ERR-NATIVE-CATALOG-UNAVAILABLE"

// NativeCatalogAction is what a native tool refresh command asks for.
type NativeCatalogAction string

const (
	NativeCatalogPrepare NativeCatalogAction = "prepare"
	NativeCatalogCancel  NativeCatalogAction = "cancel"
)

// NativeCatalogRefreshStatus is where a prepared refresh stands.
type NativeCatalogRefreshStatus string

const (
	NativeRefreshPending    NativeCatalogRefreshStatus = "pending"
	NativeRefreshConsumed   NativeCatalogRefreshStatus = "consumed"
	NativeRefreshSuperseded NativeCatalogRefreshStatus = "superseded"
	NativeRefreshCancelled  NativeCatalogRefreshStatus = "cancelled"
)

type ToolCatalogFingerprint struct {
	Digest string `json:"digest"`
	Count  int    `json:"count"`
}
type NativeCatalogSnapshot struct {
	ConfigRevision uint64                 `json:"config_revision"`
	Binding        BindingCoordinate      `json:"binding"`
	RouteModel     RouteModelCoordinate   `json:"route_model,omitzero"`
	NativeHome     NativeHomeAffinity     `json:"native_home"`
	Tools          ToolCatalogFingerprint `json:"tools"`
}

// EqualNativeCatalogRouteCoordinate compares the target pinned by a native
// tool refresh. Model inventory provenance and capability facts can advance
// independently; route, credential, payer, model and mode coordinates cannot.
func EqualNativeCatalogRouteCoordinate(a, b RouteModelCoordinate) bool {
	a.ObservationID, b.ObservationID = "", ""
	a.ObservationAt, b.ObservationAt = time.Time{}, time.Time{}
	a.ObservationProvenance, b.ObservationProvenance = "", ""
	a.Capabilities, b.Capabilities = nil, nil
	return a == b
}

// EqualNativeCatalogSnapshot compares all frozen native catalog inputs by
// value, while treating selected-model inventory facts as refreshable metadata.
func EqualNativeCatalogSnapshot(a, b NativeCatalogSnapshot) bool {
	return a.ConfigRevision == b.ConfigRevision && a.Binding == b.Binding &&
		a.NativeHome == b.NativeHome && a.Tools == b.Tools &&
		EqualNativeCatalogRouteCoordinate(a.RouteModel, b.RouteModel)
}

type NativeCatalogQuery struct {
	AttachmentCoordinate
	ExpectedHeadID     OpaqueID         `json:"expected_head_id"`
	ExpectedGeneration int              `json:"expected_generation"`
	ModelBindingID     OpaqueID         `json:"model_binding_id"`
	RouteModel         RouteModelIntent `json:"route_model,omitzero"`
}
type NativeCatalogCommand struct {
	NativeCatalogQuery
	CommandID           OpaqueID            `json:"command_id"`
	Action              NativeCatalogAction `json:"action"`
	ExpectedFingerprint string              `json:"expected_fingerprint,omitempty"`
	RefreshCommandID    OpaqueID            `json:"refresh_command_id,omitempty"`
}
type NativeCatalogRefreshRef struct {
	CommandID       OpaqueID              `json:"command_id"`
	ReceiptID       OpaqueID              `json:"receipt_id"`
	SourceReceiptID OpaqueID              `json:"source_receipt_id"`
	SourceSessionID string                `json:"source_session_id"`
	HeadID          OpaqueID              `json:"head_id"`
	Generation      int                   `json:"generation"`
	Snapshot        NativeCatalogSnapshot `json:"snapshot"`
}
type NativeCatalogRefreshState struct {
	NativeCatalogRefreshRef
	State       NativeCatalogRefreshStatus `json:"state"`
	OperationID OpaqueID                   `json:"operation_id,omitempty"`
}
type NativeCatalogOffer struct {
	PendingStale    bool                       `json:"pending_stale"`
	Conversation    ConversationCoordinate     `json:"conversation"`
	Available       bool                       `json:"available"`
	Reason          string                     `json:"reason"`
	Fingerprint     string                     `json:"fingerprint,omitempty"`
	Snapshot        NativeCatalogSnapshot      `json:"snapshot"`
	SourceReceiptID OpaqueID                   `json:"source_receipt_id,omitempty"`
	SourceSessionID string                     `json:"source_session_id,omitempty"`
	Refresh         *NativeCatalogRefreshState `json:"refresh,omitempty"`
	ProviderEffect  bool                       `json:"provider_effect"`
}

// Host authority captures metadata; Store owns durable validation/mutation.
type NativeCatalogControl interface {
	InspectNativeCatalog(context.Context, NativeCatalogQuery) (NativeCatalogOffer, error)
	RefreshNativeCatalog(context.Context, NativeCatalogCommand) (ConversationMutation, error)
}
type NativeCatalogStore interface {
	LoadNativeCatalogAction(context.Context, NativeCatalogCommand) (*ConversationMutation, error)
	InspectNativeCatalog(context.Context, NativeCatalogQuery, NativeCatalogSnapshot) (NativeCatalogOffer, error)
	RefreshNativeCatalog(context.Context, NativeCatalogCommand, NativeCatalogSnapshot) (ConversationMutation, error)
	LoadNativeCatalogRefresh(context.Context, SendCommand, Accepted, NativeCatalogSnapshot) (*NativeCatalogRefreshRef, error)
}
