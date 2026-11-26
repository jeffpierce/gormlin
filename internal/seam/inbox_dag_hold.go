package seam

// InboxDAGHold correlates a hold notice with the durable DAG transition.
type InboxDAGHold struct {
	RunID      OpaqueID `json:"run_id"`
	TaskID     OpaqueID `json:"task_id"`
	HoldID     OpaqueID `json:"hold_id"`
	Generation int64    `json:"generation"`
	OwnerID    OpaqueID `json:"owner_id"`
}
