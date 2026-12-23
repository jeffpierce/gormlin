package seam

// The kinds of notice a Jobs run gives its parent.
const (
	DAGNoticeHold       = "hold"                // a worker asked for a ruling
	DAGNoticeReviewHold = "review_hold"         // a reviewer rejected a task and no retry is left
	DAGNoticeWorktree   = "worktree_hold"       // a task is held: its worktree could not be made
	DAGNoticeStalled    = "dispatch_stalled"    // an admitted attempt has not started
	DAGNoticeOffer      = "review_offer_failed" // finished work was not offered for review
)

// InboxDAGHold correlates a notice about a run with the durable DAG transition.
type InboxDAGHold struct {
	RunID      OpaqueID `json:"run_id"`
	TaskID     OpaqueID `json:"task_id"`
	AttemptID  OpaqueID `json:"attempt_id,omitempty"`
	HoldID     OpaqueID `json:"hold_id"`
	Kind       string   `json:"kind,omitempty"`
	Generation int64    `json:"generation"`
	OwnerID    OpaqueID `json:"owner_id"`
}

// IsHold reports whether the notice asks for a ruling or a control. A notice
// saved before kinds were recorded is a hold.
func (h InboxDAGHold) IsHold() bool {
	return h.Kind != DAGNoticeStalled && h.Kind != DAGNoticeOffer
}
