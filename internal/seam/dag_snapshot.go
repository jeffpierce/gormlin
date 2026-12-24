package seam

import "time"

type DAGResultRef struct {
	ResultID  OpaqueID          `json:"result_id"`
	ReceiptID OpaqueID          `json:"receipt_id"`
	Sequence  int64             `json:"sequence"`
	Source    ChildResultSource `json:"source"`
	Outcome   Outcome           `json:"outcome"`
	// Turn is the attempt's turn this result ended; zero for a result that is
	// not a turn. Open says the turn ended without finishing the task.
	Turn int  `json:"turn,omitempty"`
	Open bool `json:"open,omitempty"`
	// ObservedAt is when the child's result was observed: the attempt's end.
	// Absent when the saved result carries no readable time.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}
type DAGDependencyRef struct {
	TaskID    OpaqueID `json:"task_id"`
	AttemptID OpaqueID `json:"attempt_id"`
	ResultID  OpaqueID `json:"result_id"`
	ReceiptID OpaqueID `json:"receipt_id"`
}
type DAGAttemptSnapshot struct {
	OrdinaryOrphanRetry *DAGOrdinaryOrphanRetryReceipt `json:"ordinary_orphan_retry,omitempty"`
	NativeAbandonRetry  *DAGNativeAbandonRetryReceipt  `json:"native_abandon_retry,omitempty"`
	AttemptID           OpaqueID                       `json:"attempt_id"`
	Ordinal             int                            `json:"ordinal"`
	State               DAGTaskState                   `json:"state"`
	WorkOriginID        OpaqueID                       `json:"work_origin_id"`
	Child               ConversationCoordinate         `json:"child"`
	ChildReceiptID      OpaqueID                       `json:"child_receipt_id"`
	ConfigRevision      uint64                         `json:"config_revision"`
	OperationID         OpaqueID                       `json:"operation_id,omitempty"`
	Results             []DAGResultRef                 `json:"results"`
	Dependencies        []DAGDependencyRef             `json:"dependencies"`
	CancelRequested     bool                           `json:"cancel_requested"`
	CancelResponse      string                         `json:"cancel_response,omitempty"`
	Reason              string                         `json:"reason,omitempty"`
	CreatedAt           time.Time                      `json:"created_at"`
	Worktree            *DAGWorktree                   `json:"worktree,omitempty"`
	Reports             []DAGWorkerReport              `json:"reports,omitempty"`
	// Turn is the turn the attempt is on: the one running, waited for or that
	// ended it. MaxTurns is the task's cap, absent without one.
	Turn     int `json:"turn,omitempty"`
	MaxTurns int `json:"max_turns,omitempty"`
	// Level is the routing level the pool chose this attempt at (pool tasks only).
	Level      *int                  `json:"level,omitempty"`
	Verdict    *DAGReviewVerdict     `json:"review_verdict,omitempty"`
	Escalation *DAGEscalationReceipt `json:"escalation,omitempty"`
	// Operator is the ruling an operator or agent gave on this attempt's review hold.
	Operator *DAGOperatorReceipt `json:"operator_ruling,omitempty"`
}
type DAGTaskSnapshot struct {
	TaskID            OpaqueID             `json:"task_id"`
	Spec              DAGTaskSpec          `json:"spec"`
	State             DAGTaskState         `json:"state"`
	Reason            string               `json:"reason,omitempty"`
	CurrentAttemptID  OpaqueID             `json:"current_attempt_id,omitempty"`
	EffectiveResultID OpaqueID             `json:"effective_result_id,omitempty"`
	Attempts          []DAGAttemptSnapshot `json:"attempts"`
	// ReviewHold is the host's record of a hold a reviewer's verdict caused; absent on every other task.
	ReviewHold *DAGReviewHold `json:"review_hold,omitempty"`
	// GatedBy names the held task a pending task waits behind, directly or
	// through other waiting tasks; absent when nothing it waits on is held.
	GatedBy OpaqueID `json:"gated_by,omitempty"`
	// WorktreeHeld says the worktree of the task's next start could not be made and the
	// task waits for a Retry or a Cancel. That start has no attempt; the task may have none.
	WorktreeHeld bool `json:"worktree_held,omitempty"`
}
type DAGRunSummary struct {
	StopRequested bool                   `json:"stop_requested"`
	Progress      *DAGTaskCounts         `json:"progress,omitempty"`
	RunID         OpaqueID               `json:"run_id"`
	Sequence      int64                  `json:"sequence"`
	Title         string                 `json:"title"`
	State         DAGTaskState           `json:"state"`
	Revision      int64                  `json:"revision"`
	Parent        ConversationCoordinate `json:"parent"`
	CreatedAt     time.Time              `json:"created_at"`
	// EndedAt is when the run's last task result was observed; present only on a finished run whose results carry a time.
	EndedAt *time.Time `json:"ended_at,omitempty"`
}
type DAGLogEntry struct {
	CommandID OpaqueID  `json:"command_id,omitempty"`
	ReceiptID OpaqueID  `json:"receipt_id,omitempty"`
	Sequence  int64     `json:"sequence"`
	TaskID    OpaqueID  `json:"task_id,omitempty"`
	AttemptID OpaqueID  `json:"attempt_id,omitempty"`
	Event     string    `json:"event"`
	Reason    string    `json:"reason,omitempty"`
	Outcome   Outcome   `json:"outcome,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}
type DAGRunSnapshot struct {
	DAGRunSummary
	Workspace         *DAGRunWorkspace      `json:"workspace,omitempty"`
	LogExport         *DAGLogExportReceipt  `json:"log_export,omitempty"`
	LogExportIssue    string                `json:"log_export_issue,omitempty"`
	DefinitionDigest  string                `json:"definition_digest"`
	ParentBinding     WorkBindingIntent     `json:"parent_binding"`
	ParentRouteModel  *RouteModelCoordinate `json:"parent_route_model,omitempty"`
	Tasks             []DAGTaskSnapshot     `json:"tasks"`
	Logs              []DAGLogEntry         `json:"logs"`
	LogsPrunedThrough int64                 `json:"logs_pruned_through"`
}
type DAGSnapshot struct {
	ConfigurationRevision uint64            `json:"configuration_revision"`
	Agents                []DAGAgentSummary `json:"agents"`
	GeneratedAt           time.Time         `json:"generated_at"`
	Holds                 []DAGHoldSnapshot `json:"holds"`
	HoldsHasMore          bool              `json:"holds_has_more"`
	NextHoldSequence      int64             `json:"next_hold_sequence,omitempty"`
	SchemaVersion         string            `json:"schema_version"`
	Revision              int64             `json:"revision"`
	Runs                  []DAGRunSummary   `json:"runs"`
	Run                   *DAGRunSnapshot   `json:"run,omitempty"`
	HasMore               bool              `json:"has_more"`
	NextBeforeSequence    int64             `json:"next_before_sequence,omitempty"`
}

// Counts describe observed task states, not estimated effort or tool steps.
type DAGTaskCounts struct {
	Total       int `json:"total"`
	Completed   int `json:"completed"`
	Active      int `json:"active"`
	Held        int `json:"held"`
	Failed      int `json:"failed"`
	Cancelled   int `json:"cancelled"`
	Pending     int `json:"pending"`
	Interrupted int `json:"interrupted"`
}

// DAGAgentBatchSize bounds distinct Palace lookups in one projection.
const DAGAgentBatchSize = 33

// Definition metadata is current at ConfigurationRevision, not historical intent.
type DAGAgentSummary struct {
	Dismissal          *DAGLaneDismissal     `json:"dismissal,omitempty"`
	StandingAgentID    OpaqueID              `json:"standing_agent_id"`
	DefinitionRevision uint64                `json:"definition_revision,omitempty"`
	DefinitionRefusal  *StandingAgentRefusal `json:"definition_refusal,omitempty"`
	DisplayName        string                `json:"display_name,omitempty"`
	Enabled            *bool                 `json:"enabled,omitempty"`
}

// DAGLaneDismissal qualifies view eviction only, never work cancellation.
type DAGLaneDismissal struct {
	Allowed       bool                   `json:"allowed"`
	Reason        DAGLaneDismissalReason `json:"reason"`
	ActivityToken string                 `json:"activity_token"`
}
