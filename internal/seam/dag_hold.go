package seam

import (
	"context"
	"time"
)

const (
	DAGHoldRequestSchema   = "gormlin.dag.hold.request.v1"
	DAGHoldRulingSchema    = "gormlin.dag.hold.ruling.v1"
	DAGHoldMutationSchema  = "gormlin.dag.hold.mutation.v1"
	DAGHoldWaitReplySchema = "gormlin.dag.hold.reply.v1"
)

// DAGWorkerIdentity is stamped by the host, never decoded from tool arguments.
type DAGWorkerIdentity struct {
	OperationID     OpaqueID
	ToolCallID      string
	StandingAgentID OpaqueID
	ConfigRevision  ConfigRevision
	Origin          AcceptedOrigin
}

type DAGHoldProposal struct {
	ProposalID OpaqueID `json:"proposal_id,omitempty"`
	Summary    string   `json:"summary"`
	Resolution string   `json:"resolution"`
}
type DAGHoldRequest struct {
	Question string           `json:"question"`
	Evidence string           `json:"evidence,omitempty"`
	Proposal *DAGHoldProposal `json:"proposal,omitempty"`
}
type DAGHoldRuling struct {
	RulingID   OpaqueID      `json:"ruling_id"`
	ReceiptID  OpaqueID      `json:"receipt_id"`
	CommandID  OpaqueID      `json:"command_id"`
	Action     DAGHoldAction `json:"action"`
	Reply      string        `json:"reply,omitempty"`
	ProposalID OpaqueID      `json:"proposal_id,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	ReceivedAt *time.Time    `json:"received_at,omitempty"`
}
type DAGHoldSnapshot struct {
	HoldID                    OpaqueID               `json:"hold_id"`
	Sequence                  int64                  `json:"sequence"`
	Generation                int64                  `json:"generation"`
	RunID                     OpaqueID               `json:"run_id"`
	TaskID                    OpaqueID               `json:"task_id"`
	AttemptID                 OpaqueID               `json:"attempt_id"`
	WorkOriginID              OpaqueID               `json:"work_origin_id"`
	OperationID               OpaqueID               `json:"operation_id"`
	ToolCallID                string                 `json:"tool_call_id"`
	Child                     ConversationCoordinate `json:"child"`
	State                     string                 `json:"state"`
	Question                  string                 `json:"question"`
	Evidence                  string                 `json:"evidence,omitempty"`
	Order                     string                 `json:"order"`
	Proposal                  *DAGHoldProposal       `json:"proposal,omitempty"`
	Ruling                    *DAGHoldRuling         `json:"ruling,omitempty"`
	CreatedAt                 time.Time              `json:"created_at"`
	UpdatedAt                 time.Time              `json:"updated_at"`
	WorkerAvailable           bool                   `json:"worker_available"`
	CanReply                  bool                   `json:"can_reply"`
	CanApprove                bool                   `json:"can_approve"`
	CanCancel                 bool                   `json:"can_cancel"`
	UnavailableReason         string                 `json:"unavailable_reason,omitempty"`
	ApprovalUnavailableReason string                 `json:"approval_unavailable_reason,omitempty"`
}
type DAGHoldRulingCommand struct {
	Endpoint               SurfaceEndpoint `json:"-"`
	CommandID              OpaqueID        `json:"command_id"`
	TraceID                OpaqueID        `json:"trace_id"`
	ExpectedRevision       int64           `json:"expected_revision,omitempty"`
	ExpectedConfigRevision uint64          `json:"expected_config_revision,omitempty"`
	RunID                  OpaqueID        `json:"run_id"`
	TaskID                 OpaqueID        `json:"task_id"`
	ExpectedAttemptID      OpaqueID        `json:"expected_attempt_id,omitempty"` // optional hint; the ruling lands on the task's current open hold
	HoldID                 OpaqueID        `json:"hold_id,omitempty"`             // optional hint, same
	Action                 DAGHoldAction   `json:"action"`
	Reply                  string          `json:"reply,omitempty"`
	ProposalID             OpaqueID        `json:"proposal_id,omitempty"`
}
type DAGHoldMutation struct {
	SchemaVersion  string      `json:"schema_version"`
	CommandID      OpaqueID    `json:"command_id"`
	TraceID        OpaqueID    `json:"trace_id"`
	ReceiptID      OpaqueID    `json:"receipt_id"`
	RunID          OpaqueID    `json:"run_id"`
	TaskID         OpaqueID    `json:"task_id"`
	AttemptID      OpaqueID    `json:"attempt_id"`
	HoldID         OpaqueID    `json:"hold_id"`
	HoldGeneration int64       `json:"hold_generation"`
	RulingID       OpaqueID    `json:"ruling_id,omitempty"`
	Revision       int64       `json:"revision"`
	Applied        bool        `json:"applied"`
	Disposition    string      `json:"disposition"`
	Error          *TypedError `json:"error,omitempty"`
}
type DAGHoldWaitReply struct {
	SchemaVersion  string           `json:"schema_version"`
	HoldID         OpaqueID         `json:"hold_id"`
	HoldGeneration int64            `json:"hold_generation"`
	RunID          OpaqueID         `json:"run_id"`
	TaskID         OpaqueID         `json:"task_id"`
	AttemptID      OpaqueID         `json:"attempt_id"`
	Ruling         DAGHoldRuling    `json:"ruling"`
	Proposal       *DAGHoldProposal `json:"proposal,omitempty"`
}
type DAGHoldControl interface {
	RuleHold(context.Context, DAGHoldRulingCommand) (DAGHoldMutation, error)
}
type DAGWorkerHolds interface {
	WaitForRuling(context.Context, DAGWorkerIdentity, DAGHoldRequest) (DAGHoldWaitReply, error)
}
