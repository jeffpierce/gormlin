package seam

import "time"

const WakeStopSchema = "gormlin.work.wake-stop.v1"

// WakeStopCommand withdraws one exact, unadmitted wake. It carries no new
// target, head, binding or provider operation; those remain origin-owned.
type WakeStopCommand struct {
	CommandID        OpaqueID `json:"command_id"`
	WakeWorkOriginID OpaqueID `json:"wake_work_origin_id"`
	ProducerRevision int64    `json:"producer_revision"`
}

type WakeStopReceipt struct {
	SchemaVersion string                 `json:"schema_version"`
	StopID        OpaqueID               `json:"stop_id"`
	OperationID   OpaqueID               `json:"operation_id"`
	ReceiptID     OpaqueID               `json:"receipt_id"`
	Command       WakeStopCommand        `json:"command"`
	Producer      WorkProducerIdentity   `json:"producer"`
	Destination   ConversationCoordinate `json:"destination"`
	Outcome       Outcome                `json:"outcome"`
	RequestDigest string                 `json:"request_digest"`
	CreatedAt     time.Time              `json:"created_at"`
}

// A stopped item has a withdrawal receipt. An already-admitted item is never
// implicitly cancelled: its operation may also contain other inbox sources.
// Invocation is retained only for historical standalone wake dispatches.
type WakeStopReply struct {
	Disposition string           `json:"disposition"`
	Stop        *WakeStopReceipt `json:"stop,omitempty"`
	Invocation  *WorkInvocation  `json:"invocation,omitempty"`
	Replayed    bool             `json:"replayed"`
}
