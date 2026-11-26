package seam

import "time"

const WakeAdmissionSchema = "gormlin.work.wake-admission.v1"
const WorkQueuedSchema = "gormlin.conversation.work-queued.v1"

// WakeVisibilityCursorVersion identifies durable queue-visibility cursors.
const WakeVisibilityCursorVersion = "gormlin.wake-visibility.v1"

// WakeCreateCommand admits input to an existing conversation inbox.
// Observed head, route and configuration are provenance, not delivery gates.
// The opaque producer capability and host attachment remain out of page JSON.
// InboxChildResult is set only by the child-result publisher; the queued inbox
// item carries it as presentation metadata, never as model input.
type WakeCreateCommand struct {
	InboxOrigin            InboxOrigin             `json:"inbox_origin,omitempty"`
	InboxSourceRef         string                  `json:"inbox_source_ref,omitempty"`
	InboxDAGHold           *InboxDAGHold           `json:"inbox_dag_hold,omitempty"`
	InboxAgentMessage      *InboxAgentMessage      `json:"inbox_agent_message,omitempty"`
	InboxChildResult       *InboxChildResult       `json:"inbox_child_result,omitempty"`
	CommandID              OpaqueID                `json:"command_id"`
	ProducerRevision       int64                   `json:"producer_revision"`
	ParentWorkOriginID     *OpaqueID               `json:"parent_work_origin_id,omitempty"`
	Source                 ConversationCoordinate  `json:"source"`
	Destination            ConversationCoordinate  `json:"destination"`
	Binding                WorkBindingIntent       `json:"binding"`
	RouteModel             *RouteModelCoordinate   `json:"route_model,omitempty"`
	ExpectedConfigRevision uint64                  `json:"expected_config_revision"`
	Input                  Content                 `json:"input"`
	Upstream               *UpstreamWorkCoordinate `json:"upstream,omitempty"`
	OriginalAttachment     *AttachmentCoordinate   `json:"-"`
}

// WakeAdmission is durable queue acceptance, never provider acceptance.
type WakeAdmission struct {
	SchemaVersion      string                  `json:"schema_version"`
	WorkOriginID       OpaqueID                `json:"work_origin_id"`
	CommandID          OpaqueID                `json:"command_id"`
	OperationID        OpaqueID                `json:"operation_id"`
	TraceID            OpaqueID                `json:"trace_id"`
	ReceiptID          OpaqueID                `json:"receipt_id"`
	Producer           WorkProducerIdentity    `json:"producer"`
	ProducerRevision   int64                   `json:"producer_revision"`
	ParentWorkOriginID *OpaqueID               `json:"parent_work_origin_id,omitempty"`
	Source             ConversationCoordinate  `json:"source"`
	Destination        ConversationCoordinate  `json:"destination"`
	Binding            WorkBindingIntent       `json:"binding"`
	RouteModel         *RouteModelCoordinate   `json:"route_model,omitempty"`
	ConfigRevision     uint64                  `json:"config_revision"`
	Upstream           *UpstreamWorkCoordinate `json:"upstream,omitempty"`
	WakeSequence       int64                   `json:"wake_sequence"`
	Frame              FrameCoordinate         `json:"frame"`
	CreatedAt          time.Time               `json:"created_at"`
}

// WorkQueuedEvent is a structured input event, not assistant prose or a result.
type WorkQueuedEvent struct {
	SchemaVersion string                 `json:"schema_version"`
	WorkOriginID  OpaqueID               `json:"work_origin_id"`
	OperationID   OpaqueID               `json:"operation_id"`
	ReceiptID     OpaqueID               `json:"receipt_id"`
	Producer      WorkProducerIdentity   `json:"producer"`
	Source        ConversationCoordinate `json:"source"`
	Destination   ConversationCoordinate `json:"destination"`
	WakeSequence  int64                  `json:"wake_sequence"`
	AgentMessage  *InboxAgentMessage     `json:"agent_message,omitempty"`
	SentAt        *time.Time             `json:"sent_at,omitempty"`
	Input         Content                `json:"input"`
}

type PendingWake struct {
	Admission WakeAdmission `json:"admission"`
	// QueueSequence orders this publication in the current durable visibility
	// stream. A recovered wake keeps its original admission sequence.
	QueueSequence int64      `json:"queue_sequence"`
	State         InboxState `json:"state"`
	Input         Content    `json:"input"`
}

type PendingWakePage struct {
	Target          ConversationCoordinate `json:"target"`
	Wakes           []PendingWake          `json:"wakes"`
	CursorVersion   string                 `json:"cursor_version"`
	ThroughSequence int64                  `json:"through_sequence"`
	HasMore         bool                   `json:"has_more"`
}
