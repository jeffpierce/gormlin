package seam

import "time"

const SchemaContextNotice = "gormlin.message.context_notice.v1"

// ContextNoticePayload is the fallback page-visible conversation frame. Durable
// conversation notices remain owned by ConversationNoticeStore.
type ContextNoticePayload struct {
	Code        string           `json:"code"`
	Message     string           `json:"message"`
	OperationID OpaqueID         `json:"operation_id"`
	ObservedAt  time.Time        `json:"observed_at"`
	Delivery    *FrameCoordinate `json:"delivery,omitempty"`
}
