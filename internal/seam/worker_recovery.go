package seam

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// WorkerRecoveryInvocation is constructed by host tool ingress, never decoded
// from model arguments. Durable tool name and complete arguments qualify it.
type WorkerRecoveryInvocation struct {
	Actor LiveControlActor `json:"actor"`
	Call  ToolCall         `json:"call"`
}

type WorkerRecoveryRequest struct {
	Action                    string   `json:"action"`
	OperationID               OpaqueID `json:"operation_id,omitempty"`
	ExpectedHeadID            OpaqueID `json:"expected_head_id,omitempty"`
	ExpectedGeneration        *int     `json:"expected_generation,omitempty"`
	ObservationID             OpaqueID `json:"observation_id,omitempty"`
	AcknowledgeUncertainty    *bool    `json:"acknowledge_uncertainty,omitempty"`
	RunID                     OpaqueID `json:"run_id,omitempty"`
	TaskID                    OpaqueID `json:"task_id,omitempty"`
	ExpectedAttemptID         OpaqueID `json:"expected_attempt_id,omitempty"`
	NativeAbandonReceiptID    OpaqueID `json:"native_abandon_receipt_id,omitempty"`
	AcknowledgeUnknownOutcome *bool    `json:"acknowledge_unknown_outcome,omitempty"`
}

type WorkerRecoveryReply struct {
	Action            string                    `json:"action"`
	AttachmentReceipt *ConversationMutation     `json:"attachment_receipt,omitempty"`
	Inspection        *OrphanInspection         `json:"inspection,omitempty"`
	Abandonment       *NativeOrphanReleaseReply `json:"abandonment,omitempty"`
	Retry             *DAGMutation              `json:"retry,omitempty"`
}

type WorkerRecovery interface {
	RecoverWorker(context.Context, WorkerRecoveryInvocation) (WorkerRecoveryReply, error)
}

// Conversation owns actor and target qualification. DAG keeps its own retry
// writer; the message facade forwards the exactly qualified retry command.
type WorkerRecoveryStore interface {
	InspectNativeWorkerRecovery(context.Context, WorkerRecoveryInvocation) (WorkerRecoveryReply, error)
	AbandonNativeWorkerRecovery(context.Context, WorkerRecoveryInvocation) (WorkerRecoveryReply, error)
	QualifyWorkerRecoveryRetry(context.Context, WorkerRecoveryInvocation) (DAGTaskCommand, error)
}

// Action and arguments are deliberately excluded: changed reuse of a tool call
// must fail durable argument qualification, not obtain a new effect identity.
func WorkerRecoveryCommandID(inv WorkerRecoveryInvocation) OpaqueID {
	raw, _ := json.Marshal([]string{"gormlin.worker_recovery.command.v1", string(inv.Actor.OperationID), inv.Actor.ToolCallID})
	sum := sha256.Sum256(raw)
	return OpaqueID(hex.EncodeToString(sum[:]))
}
