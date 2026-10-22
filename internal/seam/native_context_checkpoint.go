package seam

import (
	"context"
	"time"
)

// NativeContextCheckpoint records provider-observed compaction continuity at
// one immutable accepted conversation head. It stores no transcript body.
type NativeContextCheckpoint struct {
	ID                   OpaqueID                           `json:"id"`
	ConversationID       OpaqueID                           `json:"conversation_id"`
	HeadID               OpaqueID                           `json:"head_id"`
	Generation           int                                `json:"generation"`
	CreatedByOperationID OpaqueID                           `json:"created_by_operation_id"`
	SourceReceiptID      OpaqueID                           `json:"source_receipt_id"`
	SourceSession        ProviderSession                    `json:"source_session"`
	Observation          NativeContextCompactionObservation `json:"observation"`
	CreatedAt            time.Time                          `json:"created_at"`
}

type NativeContextCheckpointStore interface {
	BeginNativeContextCompaction(context.Context, NativeContextCompactionIntent) error
	ResolveNativeContextCompaction(context.Context, ContextCheckpointTarget, string, *UnderlyingCause) error
	ConfirmNativeContextCompaction(context.Context, ContextCheckpointTarget, ContinuationDecision, NativeContextCompactionObservation) (*NativeContextCheckpoint, error)
	LoadUnresolvedNativeContextCompaction(context.Context, ContextCheckpointTarget, OpaqueID) (*NativeContextCompactionRecord, error)
	SaveNativeContextCheckpoint(context.Context, ContextCheckpointTarget, NativeContextCheckpoint) error
	LoadNativeContextCheckpoint(context.Context, ContextCheckpointTarget, OpaqueID) (*NativeContextCheckpoint, error)
}

// NativeContextCheckpointStatus is body-free provider confirmation for the
// operator. It does not infer a token delta from a compaction notification.
type NativeContextCheckpointStatus struct {
	ID                OpaqueID  `json:"id"`
	Generation        int       `json:"generation"`
	ProviderSessionID string    `json:"provider_session_id"`
	ProviderTurnID    string    `json:"provider_turn_id"`
	ItemID            string    `json:"item_id"`
	ObservedAt        time.Time `json:"observed_at"`
}

type NativeContextCheckpointStatusReader interface {
	ReadNativeContextCheckpointStatus(context.Context, AttachmentCoordinate) (*NativeContextCheckpointStatus, error)
}
