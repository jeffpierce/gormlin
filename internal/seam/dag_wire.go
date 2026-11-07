package seam

// DAGTaskState is the closed set of states a job run, task, or attempt reports.
type DAGTaskState string

const (
	DAGStatePending     DAGTaskState = "pending"
	DAGStateReady       DAGTaskState = "ready"
	DAGStateRunning     DAGTaskState = "running"
	DAGStateCompleted   DAGTaskState = "completed"
	DAGStateFailed      DAGTaskState = "failed"
	DAGStateCancelled   DAGTaskState = "cancelled"
	DAGStateHeld        DAGTaskState = "held"
	DAGStateInterrupted DAGTaskState = "interrupted"
)

// DAGTaskAction is the closed set of operator controls on a run or task.
type DAGTaskAction string

const (
	DAGActionCancel  DAGTaskAction = "cancel"
	DAGActionRetry   DAGTaskAction = "retry"
	DAGActionStopRun DAGTaskAction = "stop_run"
	// Review-hold controls: the operator, or the agent through the dag tool, rules on a task a reviewer's verdict held.
	DAGActionAcceptAnyway DAGTaskAction = "accept_anyway"
	DAGActionRetryAt      DAGTaskAction = "retry_at"
	DAGActionCancelTask   DAGTaskAction = "cancel_task"
)

// DAGHoldAction is the closed set of rulings an operator gives a parked worker.
type DAGHoldAction string

const (
	DAGHoldReply           DAGHoldAction = "reply"
	DAGHoldApproveProposal DAGHoldAction = "approve_proposal"
	DAGHoldCancel          DAGHoldAction = "cancel"
)

// DAGWorktreeState is the closed set of states an attempt's git worktree reports.
type DAGWorktreeState string

const (
	DAGWorktreeActive      DAGWorktreeState = "active"
	DAGWorktreeOffered     DAGWorktreeState = "offered"
	DAGWorktreeEmpty       DAGWorktreeState = "empty"
	DAGWorktreeOfferFailed DAGWorktreeState = "offer_failed"
)

// DAGWorkerReportKind is the closed set of worker report kinds.
type DAGWorkerReportKind string

const (
	DAGReportCompleted DAGWorkerReportKind = "completed"
	DAGReportSuggested DAGWorkerReportKind = "suggested"
)

// DAGLaneDismissalReason is the closed set of reasons a Board lane can or cannot be dismissed.
type DAGLaneDismissalReason string

const (
	DAGDismissSettled       DAGLaneDismissalReason = "settled"
	DAGDismissWorkUnsettled DAGLaneDismissalReason = "work_unsettled"
)

// DAGRunStopCommand is the Stop-run subset of DAGTaskCommand: the page sends it
// with Action stop_run and the exact run revision, and the route decodes it as
// a DAGTaskCommand.
type DAGRunStopCommand struct {
	CommandID           OpaqueID      `json:"command_id"`
	Action              DAGTaskAction `json:"action"`
	RunID               OpaqueID      `json:"run_id"`
	ExpectedRunRevision int64         `json:"expected_run_revision"`
}
