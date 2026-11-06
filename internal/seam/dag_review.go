package seam

import (
	"context"
	"time"
)

// Review verdict decisions a reviewer task logs about the task it reviews.
const (
	DAGVerdictAccept = "accept"
	DAGVerdictReject = "reject"
)

// Outcomes the host records once it has acted on a reject verdict.
const (
	DAGVerdictAccepted   = "accepted"
	DAGVerdictEscalating = "escalating" // a new attempt of the reviewed task was ordered one level up
	DAGVerdictHeld       = "held"       // the reviewed task holds for the operator with the reasons
	DAGVerdictStale      = "stale"      // the reviewed task had already moved to a newer attempt
)

// DAGReviewVerdict is what a reviewer task concluded about the current attempt
// of the task named by its spec's Reviews. It is stored on the reviewer's attempt.
type DAGReviewVerdict struct {
	Decision          string    `json:"decision"`
	Reasons           string    `json:"reasons"`
	ReviewedTaskID    OpaqueID  `json:"reviewed_task_id"`
	ReviewedAttemptID OpaqueID  `json:"reviewed_attempt_id"`
	Outcome           string    `json:"outcome,omitempty"`
	OutcomeReason     string    `json:"outcome_reason,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// DAGEscalationReceipt is written on the attempt that a reviewer's rejection
// caused: which reviewer attempt rejected, the level step, and the model the
// pool chose at the higher level.
type DAGEscalationReceipt struct {
	ReviewerTaskID    OpaqueID  `json:"reviewer_task_id"`
	ReviewerAttemptID OpaqueID  `json:"reviewer_attempt_id"`
	FromLevel         int       `json:"from_level"`
	ToLevel           int       `json:"to_level"`
	AccountID         string    `json:"account_id"`
	Model             string    `json:"model"`
	Reasons           string    `json:"reasons"`
	CreatedAt         time.Time `json:"created_at"`
}

// DAGWorkerVerdicts is implemented by the DAG store. The actor is the accepted
// tool caller; the verdict lands on that reviewer's current attempt.
type DAGWorkerVerdicts interface {
	LogReviewVerdict(ctx context.Context, actor LiveControlActor, decision, reasons string) (DAGReviewVerdict, error)
}
