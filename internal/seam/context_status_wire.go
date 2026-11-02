package seam

// SchemaContextStatus names the context checkpoint and handoff status query.
const SchemaContextStatus = "gormlin.context.status.v1"

// ContextStatusReply is what the page sees of a conversation's checkpoints and
// handoffs. Absent members mean the host has none to report.
type ContextStatusReply struct {
	Checkpoint          *ContextCheckpointStatus       `json:"checkpoint,omitempty"`
	NativeCheckpoint    *NativeContextCheckpointStatus `json:"native_checkpoint,omitempty"`
	Rollover            *ContextRolloverStatus         `json:"rollover,omitempty"`
	PredecessorRollover *ContextRolloverStatus         `json:"predecessor_rollover,omitempty"`
}

// ContextRolloverStatus is the page projection of a context handoff.
type ContextRolloverStatus struct {
	CommandID        OpaqueID                `json:"command_id"`
	Phase            string                  `json:"phase"`
	Cause            string                  `json:"cause,omitempty"`
	Predecessor      ConversationCoordinate  `json:"predecessor"`
	Successor        *ConversationCoordinate `json:"successor,omitempty"`
	SessionMemoryRef string                  `json:"session_memory_ref,omitempty"`
	HandoffMemoryRef string                  `json:"handoff_memory_ref,omitempty"`
}

// ContextStatusRequest names the exact attachment whose context status is read.
type ContextStatusRequest struct {
	AttachmentCoordinate
}
