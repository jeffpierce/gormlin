package seam

import "context"

const SchemaNativeOrphanAbandoned = "gormlin.conversation.native-orphan-abandoned.v1"

// NativeAbandonContext authorizes fresh committed-context import after an explicit
// local abandonment. It is not provider terminal evidence or a RecoveryGrant.
type NativeAbandonContext struct {
	ReceiptID        OpaqueID         `json:"receipt_id"`
	OperationID      OpaqueID         `json:"operation_id"`
	ConversationID   OpaqueID         `json:"conversation_id"`
	HeadID           OpaqueID         `json:"head_id"`
	Generation       int              `json:"generation"`
	Authority        AttemptAuthority `json:"authority"`
	CredentialSource string           `json:"credential_source"`
}

type NativeOrphanReleaseReply struct {
	Recovery *WorkerRecoveryInvocation `json:"recovery_actor,omitempty"`
	OrphanReleaseReply
	Context NativeAbandonContext `json:"context"`
}

// NativeOrphanRecovery never controls or claims to stop the remote provider.
type NativeOrphanRecovery interface {
	AbandonNativeOrphan(context.Context, OrphanReleaseCommand) (NativeOrphanReleaseReply, error)
}
