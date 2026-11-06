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
	DAGVerdictAccepted          = "accepted"
	DAGVerdictEscalating        = "escalating" // a new attempt of the reviewed task was ordered one level up
	DAGVerdictHeld              = "held"       // the reviewed task holds for the operator with the reasons
	DAGVerdictStale             = "stale"      // the reviewed task had already moved to a newer attempt
	DAGVerdictOperatorAccepted  = "operator_accepted"
	DAGVerdictOperatorCancelled = "operator_cancelled"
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
	ReviewerTaskID    OpaqueID `json:"reviewer_task_id"`
	ReviewerAttemptID OpaqueID `json:"reviewer_attempt_id"`
	FromLevel         int      `json:"from_level"`
	ToLevel           int      `json:"to_level"`
	AccountID         string   `json:"account_id"`
	Model             string   `json:"model"`
	Reasons           string   `json:"reasons"`
	// Actor is "reviewer" (empty on older receipts) or "operator"/"agent" when a ruling on a review hold ordered the retry.
	Actor     string    `json:"actor,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DAGWorkerVerdicts is implemented by the DAG store. The actor is the accepted
// tool caller; the verdict lands on that reviewer's current attempt.
type DAGWorkerVerdicts interface {
	LogReviewVerdict(ctx context.Context, actor LiveControlActor, decision, reasons string) (DAGReviewVerdict, error)
}

// DAGOperatorReceipt records a ruling on a review hold: who ruled, what they
// ruled and the rejection it answered. Retry rulings also write an escalation
// receipt (actor operator or agent) on the attempt they order.
type DAGOperatorReceipt struct {
	Action    DAGTaskAction `json:"action"`
	Actor     string        `json:"actor"`
	Reason    string        `json:"reason,omitempty"`
	CreatedAt time.Time     `json:"created_at"`
}

// DAGReviewHold is the host's record of why a task waits on a reviewer's
// verdict. Summary is the sentence every surface shows; Actions are the
// controls that rule on it, and RetryChoices are the retry_at targets.
type DAGReviewHold struct {
	Kind         string           `json:"kind"` // "rejected" or "no_verdict"
	Attempts     int              `json:"attempts"`
	FirstReason  string           `json:"first_reason,omitempty"`
	Cause        string           `json:"cause"`
	Summary      string           `json:"summary"`
	Actions      []DAGTaskAction  `json:"actions"`
	RetryChoices []DAGRetryChoice `json:"retry_choices"`
}

// DAGRetryChoice is one place a retry_at ruling can send the task: a pool
// member, the task's pinned model, or the reviewer again.
type DAGRetryChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Level *int   `json:"level,omitempty"`
}
