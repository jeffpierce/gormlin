package seam

import (
	"context"
	"time"
)

const WorkerRosterSchema = "gormlin.worker.roster.read.v1"

type WorkerRosterState string

// Held and interrupted are terminal states, distinct from unavailable live status.
const (
	WorkerRosterUnavailable  WorkerRosterState = "unavailable"
	WorkerRosterAdmitted     WorkerRosterState = "admitted"
	WorkerRosterQueued       WorkerRosterState = "queued"
	WorkerRosterRunning      WorkerRosterState = "running"
	WorkerRosterOperatorWait WorkerRosterState = "operator_wait"
	WorkerRosterCancelling   WorkerRosterState = "cancelling"
	WorkerRosterCompleted    WorkerRosterState = "completed"
	WorkerRosterFailed       WorkerRosterState = "failed"
	WorkerRosterCancelled    WorkerRosterState = "cancelled"
	WorkerRosterHeld         WorkerRosterState = "held"
	WorkerRosterInterrupted  WorkerRosterState = "interrupted"
)

// WorkerRosterRunStatus is the retained placement of a child's Jobs run when
// the active producer is unavailable. An empty status leaves the ordinary row unchanged.
type WorkerRosterRunStatus string

const (
	WorkerRosterRunArchived WorkerRosterRunStatus = "archived"
	WorkerRosterRunGone     WorkerRosterRunStatus = "gone"
)

type WorkerRosterRow struct {
	WorkOriginID         OpaqueID                `json:"work_origin_id"`
	AdmissionOperationID OpaqueID                `json:"admission_operation_id"`
	OperationID          OpaqueID                `json:"operation_id,omitempty"`
	ConversationID       OpaqueID                `json:"conversation_id"`
	CurrentTarget        *ConversationCoordinate `json:"current_target,omitempty"`
	InvocationSequence   uint64                  `json:"invocation_sequence,omitempty"`
	RolloverPending      bool                    `json:"rollover_pending,omitempty"`
	RolloverCommandID    OpaqueID                `json:"rollover_command_id,omitempty"`
	StandingAgentID      OpaqueID                `json:"standing_agent_id"`
	ParentConversationID OpaqueID                `json:"parent_conversation_id"`
	RootConversationID   OpaqueID                `json:"root_conversation_id"`
	Title                string                  `json:"title"`
	MetadataRevision     int64                   `json:"metadata_revision"`
	RequestedModel       string                  `json:"requested_model,omitempty"`
	ActualModel          string                  `json:"actual_model,omitempty"`
	State                WorkerRosterState       `json:"state"`
	Reason               string                  `json:"reason"`
	Error                *TypedError             `json:"error,omitempty"`
	CreatedAt            time.Time               `json:"created_at"`
	AcceptedAt           *time.Time              `json:"accepted_at,omitempty"`
	FinishedAt           *time.Time              `json:"finished_at,omitempty"`
	Upstream             *UpstreamWorkCoordinate `json:"upstream,omitempty"`
	// ProviderWait is the child's current provider-route wait, copied from the
	// host's active-work read while the child is running, so the parent's
	// roster shows a cooldown without opening the child. Presentation only.
	ProviderWait *ProviderRouteWait `json:"provider_wait,omitempty"`
	// ChatGone is true when the child's chat has no transcript any more (a person deleted or archived it): the row
	// is shown from its job record, Title is the assignment's title, and there is no chat to open.
	ChatGone bool `json:"chat_gone,omitempty"`
	// These rows use their child assignment for the worker's state.
	RunStatus WorkerRosterRunStatus `json:"run_status,omitempty"`
}

type WorkerRosterPage struct {
	Rows       []WorkerRosterRow `json:"rows"`
	NextCursor string            `json:"next_cursor,omitempty"`
	ObservedAt time.Time         `json:"observed_at"`
	Available  bool              `json:"available"`
	// Loading is true when the host is still reading the retained jobs behind this page (right after start, or
	// while it is busy) and answered with what it already had: Rows may be empty or from an earlier read.
	// LoadingNote says so in plain words; the host pushes the jobs topic when the read finishes.
	Loading     bool   `json:"loading,omitempty"`
	LoadingNote string `json:"loading_note,omitempty"`
}

type WorkerRosterReader interface {
	ReadWorkerRoster(context.Context, OpaqueID, OpaqueID, string, int) (WorkerRosterPage, error)
}

type WorkerRosterStopper interface {
	StopChildForOperator(context.Context, OpaqueID, OpaqueID) (WorkerRosterStopReply, error)
}

type WorkOperatorStopReceipt struct {
	SchemaVersion      string                 `json:"schema_version"`
	StopID             OpaqueID               `json:"stop_id"`
	CommandID          OpaqueID               `json:"command_id"`
	WorkOriginID       OpaqueID               `json:"work_origin_id"`
	Producer           WorkProducerIdentity   `json:"producer"`
	Child              ConversationCoordinate `json:"child"`
	Parent             ConversationCoordinate `json:"parent"`
	LatestOperationID  OpaqueID               `json:"latest_operation_id"`
	InvocationSequence uint64                 `json:"invocation_sequence"`
	CreatedAt          time.Time              `json:"created_at"`
}

const WorkOperatorStopSchema = "gormlin.work.operator-stop.v1"

type WorkerRosterStopReply struct {
	Disposition string                   `json:"disposition"`
	Stop        *ChildStopReceipt        `json:"stop,omitempty"`
	WorkStop    *WorkOperatorStopReceipt `json:"work_stop,omitempty"`
	Invocation  *WorkInvocation          `json:"invocation,omitempty"`
}

// WorkerRosterAction is the one command the roster accepts.
type WorkerRosterAction string

const WorkerRosterActionStop WorkerRosterAction = "stop"

// WorkerRosterRequest is a roster read (Cursor, Limit, ParentConversationID)
// or a child stop (Action and WorkOriginID). The route refuses any mix.
type WorkerRosterRequest struct {
	Cursor               string             `json:"cursor,omitempty"`
	Limit                int                `json:"limit,omitempty"`
	ParentConversationID OpaqueID           `json:"parent_conversation_id,omitempty"`
	Action               WorkerRosterAction `json:"action,omitempty"`
	WorkOriginID         OpaqueID           `json:"work_origin_id,omitempty"`
	OperationID          OpaqueID           `json:"operation_id,omitempty"`
}

// WorkerRosterStopOutcome is the page's view of a settled child stop: how the
// stop was disposed and, when a running operation was cancelled, what the
// cancel observed. The retained invocation and receipts stay in the host.
type WorkerRosterStopOutcome struct {
	Disposition   string                   `json:"disposition"`
	OperationID   OpaqueID                 `json:"operation_id,omitempty"`
	WorkStop      *WorkOperatorStopReceipt `json:"work_stop,omitempty"`
	CancelOutcome CancelOutcome            `json:"cancel_outcome,omitempty"`
}
