package seam

import "context"

// Cancellation acknowledges an exact operation request, never rollback.
type ConnectionCancelRequest struct {
	Action    string   `json:"action"`
	CommandID OpaqueID `json:"command_id"`
}
type ConnectionCancelReply struct {
	SchemaVersion     string   `json:"schema_version"`
	CommandID         OpaqueID `json:"command_id"`
	Status            string   `json:"status"`
	ReceiptID         OpaqueID `json:"receipt_id,omitempty"`
	ResultingRevision uint64   `json:"resulting_revision,omitempty"`
}
type ProviderConnectionOperations interface {
	TrackConnection(OpaqueID, SurfaceEndpoint) (context.Context, func())
	CancelConnection(context.Context, OpaqueID, SurfaceEndpoint) (ConnectionCancelReply, error)
}
