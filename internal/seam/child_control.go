package seam

import "time"

// ChildCreateCommand is internal host input. Producer authority is carried
// out of band; the page cannot supply the original attachment or a capability.
type ChildCreateCommand struct {
	CommandID              OpaqueID                `json:"command_id"`
	ProducerRevision       int64                   `json:"producer_revision"`
	ParentWorkOriginID     *OpaqueID               `json:"parent_work_origin_id,omitempty"`
	Source                 ConversationCoordinate  `json:"source"`
	Destination            ConversationCoordinate  `json:"destination"`
	ChildStandingAgentID   OpaqueID                `json:"child_standing_agent_id"`
	Binding                WorkBindingIntent       `json:"binding"`
	RouteModel             *RouteModelCoordinate   `json:"route_model,omitempty"`
	ExpectedConfigRevision uint64                  `json:"expected_config_revision"`
	Title                  string                  `json:"title"`
	Effort                 string                  `json:"effort,omitempty"`
	Input                  Content                 `json:"input"`
	Upstream               *UpstreamWorkCoordinate `json:"upstream,omitempty"`
	// OperatorGrant is trusted input for non-message work owners. Ordinary
	// message children derive theirs from the accepted parent journal.
	OperatorGrant      *OperatorGrantSnapshot `json:"-"`
	OriginalAttachment *AttachmentCoordinate  `json:"-"`
}

// ChildAdmission is the immutable durable intent receipt. It is not evidence
// of provider acceptance, child execution, or current attachment liveness.
type ChildAdmission struct {
	SchemaVersion string   `json:"schema_version"`
	WorkOriginID  OpaqueID `json:"work_origin_id"`
	CommandID     OpaqueID `json:"command_id"`
	OperationID   OpaqueID `json:"operation_id"`
	TraceID       OpaqueID `json:"trace_id"`
	// ParentUnitID is the diagnostic unit that admitted the child (the
	// spawning tool call or turn), so the child's later turns, sent by the
	// work executor on its own context, still name it. Empty on admissions
	// written before it existed or admitted outside any unit.
	OperatorGrant      *OperatorGrantSnapshot  `json:"operator_grant,omitempty"`
	ParentUnitID       string                  `json:"parent_unit_id,omitempty"`
	ReceiptID          OpaqueID                `json:"receipt_id"`
	Producer           WorkProducerIdentity    `json:"producer"`
	ProducerRevision   int64                   `json:"producer_revision"`
	ParentWorkOriginID *OpaqueID               `json:"parent_work_origin_id,omitempty"`
	Source             ConversationCoordinate  `json:"source"`
	Destination        ConversationCoordinate  `json:"destination"`
	Child              ConversationCoordinate  `json:"child"`
	RootConversationID OpaqueID                `json:"root_conversation_id"`
	Binding            WorkBindingIntent       `json:"binding"`
	RouteModel         *RouteModelCoordinate   `json:"route_model,omitempty"`
	ConfigRevision     uint64                  `json:"config_revision"`
	Attachment         *ConversationAttachment `json:"attachment,omitempty"`
	Upstream           *UpstreamWorkCoordinate `json:"upstream,omitempty"`
	CatalogRevision    int64                   `json:"catalog_revision"`
	CreatedAt          time.Time               `json:"created_at"`
}
