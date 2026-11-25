package seam

import (
	"context"
	"encoding/json"
	"time"
)

const (
	SchemaRecoveryPreview = "gormlin.message.recovery.preview.v1"
	SchemaRecoveryAdopt   = "gormlin.message.recovery.adopt.v1"
)

type RecoveryPreviewRequest struct {
	ConversationID     OpaqueID `json:"conversation_id"`
	AttemptOperationID OpaqueID `json:"attempt_operation_id"`
}

type RecoveryPreviewReply struct {
	ConversationID       OpaqueID            `json:"conversation_id"`
	HeadID               OpaqueID            `json:"head_id"`
	Generation           int                 `json:"generation"`
	Attempt              RecoveryAttemptView `json:"attempt"`
	SnapshotID           OpaqueID            `json:"snapshot_id"`
	ProjectionComplete   bool                `json:"projection_complete"`
	Response             *Content            `json:"response"`
	UnsupportedItemTypes []string            `json:"unsupported_item_types"`
	Error                *TypedError         `json:"error,omitempty"`
}

// RecoveryAdoptRequest writes a previewed completed reply into the
// conversation, so it names the head and snapshot the person previewed.
type RecoveryAdoptRequest struct {
	CommandID          OpaqueID `json:"command_id"`
	ConversationID     OpaqueID `json:"conversation_id"`
	ExpectedHeadID     OpaqueID `json:"expected_head_id"`
	ExpectedGeneration int      `json:"expected_generation"`
	AttemptOperationID OpaqueID `json:"attempt_operation_id"`
	ObservationID      OpaqueID `json:"observation_id"`
	SnapshotID         OpaqueID `json:"snapshot_id"`
}

type RecoveryAdoptReply struct {
	CommandID           OpaqueID            `json:"command_id"`
	RecoveryEventID     OpaqueID            `json:"recovery_event_id"`
	RecoveryOperationID OpaqueID            `json:"recovery_operation_id"`
	ReceiptID           OpaqueID            `json:"receipt_id"`
	Outcome             string              `json:"outcome"` // adopted_completed or held
	ConversationID      OpaqueID            `json:"conversation_id"`
	HeadID              OpaqueID            `json:"head_id"`
	Generation          int                 `json:"generation"`
	Attempt             RecoveryAttemptView `json:"attempt"`
	Error               *TypedError         `json:"error,omitempty"`
}

// RecoveredProviderResponse is provider evidence. The classifier alone
// authorizes adoption; Complete only qualifies the canonical projection.
type RecoveredProviderResponse struct {
	Observation RecoveryObservation
	Items       []json.RawMessage
	Response    *Content
	Complete    bool
	Unsupported []string
	Reason      string
}

type ProviderCompletedReader interface {
	ReadCompleted(context.Context, SavedProviderAttempt, CredentialHandle) RecoveredProviderResponse
}

// ProviderCompletedMediaReader binds recovery output to the same host media
// store used by live dispatch, without retaining raw image bytes in history.
type ProviderCompletedMediaReader interface {
	ReadCompletedWithMedia(context.Context, SavedProviderAttempt, CredentialHandle, ModelMediaStore) RecoveredProviderResponse
}

type RecoveryPreviewSnapshot struct {
	SnapshotID         OpaqueID
	AttemptOperationID OpaqueID
	ConversationID     OpaqueID
	HeadID             OpaqueID
	Generation         int
	ObservationID      OpaqueID
	CreatedAt          time.Time
	Digest             string
	Recovered          RecoveredProviderResponse
}

type RecoveryAdoptionEvidence struct {
	RecoveryEvidence
	Recovered RecoveredProviderResponse
}

type RecoveryAdoptionClassifier interface {
	ClassifyAdoption(context.Context, RecoveryAdoptionEvidence) *TypedError
}

type RecoveryAdoptionCommit struct {
	EventID  OpaqueID
	Request  RecoveryAdoptRequest
	Snapshot RecoveryPreviewSnapshot
	Attempt  SavedProviderAttempt
	View     RecoveryAttemptView
	Receipt  Receipt
}

type SavedRecoveryAdoption struct {
	Request RecoveryAdoptRequest
	Reply   RecoveryAdoptReply
}

// RecoveryReceiptEvidence links a new local adoption receipt to immutable
// original provider evidence without changing that original operation outcome.
type RecoveryReceiptEvidence struct {
	SourceOperationID OpaqueID `json:"source_operation_id"`
	SourceCommandID   OpaqueID `json:"source_command_id"`
	SourceReceiptID   OpaqueID `json:"source_receipt_id"`
	SnapshotID        OpaqueID `json:"snapshot_id"`
	EventID           OpaqueID `json:"event_id"`
	Digest            string   `json:"digest"`
}

type RecoveryAdoptionStore interface {
	SaveRecoveryPreview(context.Context, RecoveryPreviewSnapshot) error
	LoadRecoveryPreview(context.Context, OpaqueID) (RecoveryPreviewSnapshot, error)
	LoadRecoveryAdoption(context.Context, OpaqueID) (*SavedRecoveryAdoption, error)
	AdoptCompletedAttempt(context.Context, RecoveryAdoptionCommit) (RecoveryAdoptReply, error)
}

type RecoveryAdoptionAuthority interface {
	PreviewRecovery(context.Context, RecoveryPreviewRequest) (RecoveryPreviewReply, error)
	AdoptRecovery(context.Context, RecoveryAdoptRequest) (RecoveryAdoptReply, error)
}
