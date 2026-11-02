package seam

import "context"

// ConnectionCancelStatus is what the host did with a cancel request: asked the
// running work to stop, found none running, or found the work already committed.
type ConnectionCancelStatus string

const (
	ConnectionCancelRequested  ConnectionCancelStatus = "requested"
	ConnectionCancelNotRunning ConnectionCancelStatus = "not_running"
	ConnectionCancelApplied    ConnectionCancelStatus = "applied"
)

// Cancellation acknowledges an exact operation request, never rollback.
type ConnectionCancelRequest struct {
	Action    string   `json:"action"`
	CommandID OpaqueID `json:"command_id"`
}
type ConnectionCancelReply struct {
	SchemaVersion     string                 `json:"schema_version"`
	CommandID         OpaqueID               `json:"command_id"`
	Status            ConnectionCancelStatus `json:"status"`
	ReceiptID         OpaqueID               `json:"receipt_id,omitempty"`
	ResultingRevision uint64                 `json:"resulting_revision,omitempty"`
}
type ProviderConnectionOperations interface {
	TrackConnection(OpaqueID, SurfaceEndpoint) (context.Context, func())
	CancelConnection(context.Context, OpaqueID, SurfaceEndpoint) (ConnectionCancelReply, error)
}
