package seam

import "time"

const ChildStopSchema = "gormlin.work.child-stop.v1"

// ChildStopCommand cancels only work that has no accepted provider invocation.
// It does not select a current view, head, binding or replacement operation.
type ChildStopCommand struct {
	CommandID         OpaqueID `json:"command_id"`
	ChildWorkOriginID OpaqueID `json:"child_work_origin_id"`
	ProducerRevision  int64    `json:"producer_revision"`
}

type ChildStopReceipt struct {
	SchemaVersion string                 `json:"schema_version"`
	StopID        OpaqueID               `json:"stop_id"`
	OperationID   OpaqueID               `json:"operation_id"`
	ReceiptID     OpaqueID               `json:"receipt_id"`
	Command       ChildStopCommand       `json:"command"`
	Producer      WorkProducerIdentity   `json:"producer"`
	Child         ConversationCoordinate `json:"child"`
	Parent        ConversationCoordinate `json:"parent"`
	Outcome       Outcome                `json:"outcome"`
	RequestDigest string                 `json:"request_digest"`
	CreatedAt     time.Time              `json:"created_at"`
}

// Exactly one of Stop and Invocation is present. already_admitted has no new
// stop receipt and never cancels the retained provider operation implicitly.
type ChildStopReply struct {
	Disposition string            `json:"disposition"`
	Stop        *ChildStopReceipt `json:"stop,omitempty"`
	Invocation  *WorkInvocation   `json:"invocation,omitempty"`
	Replayed    bool              `json:"replayed"`
}
