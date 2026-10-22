package seam

// DAGWorkerTarget is the transaction-qualified source coordinate for a live
// worker.  It deliberately contains no tool-call identity or process handle:
// live controls target the accepted work invocation, while operator holds add
// their own tool-call and parked-owner checks.
type DAGWorkerTarget struct {
	RunID           OpaqueID               `json:"run_id"`
	TaskID          OpaqueID               `json:"task_id"`
	AttemptID       OpaqueID               `json:"attempt_id"`
	WorkOriginID    OpaqueID               `json:"work_origin_id"`
	InvocationID    OpaqueID               `json:"invocation_id"`
	OperationID     OpaqueID               `json:"operation_id"`
	PrincipalID     OpaqueID               `json:"principal_id"`
	StandingAgentID OpaqueID               `json:"standing_agent_id"`
	ConfigRevision  uint64                 `json:"config_revision"`
	Child           ConversationCoordinate `json:"child"`
}
