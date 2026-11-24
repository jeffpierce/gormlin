package seam

import (
	"context"
	"encoding/json"
	"time"
)

// AcceptedOrigin is host-stamped provenance; decoded page input is never
// trusted to populate it. Journal admission validates the attachment.
type AcceptedOrigin struct {
	AttachmentCoordinate
	Kind          string `json:"kind"`
	Transport     string `json:"transport,omitempty"`
	InboxOperator *bool  `json:"inbox_operator,omitempty"`
	// Work is present only for trusted non-page dispatch; attachment ID stays empty.
	Work *AcceptedWorkOrigin `json:"work,omitempty"`
}

type FrameCoordinate struct {
	FrameID              OpaqueID `json:"frame_id"`
	ConversationID       OpaqueID `json:"conversation_id"`
	ConversationSequence int64    `json:"conversation_sequence"`
}

// ConversationFrame retains the canonical event, not a page-specific delta.
// The bridge applies its ordinary presentation projection on live and replay.
type ConversationFrame struct {
	FrameCoordinate
	OperationID   OpaqueID        `json:"operation_id"`
	SchemaVersion string          `json:"schema_version"`
	EventKey      string          `json:"-"`
	Payload       json.RawMessage `json:"payload"`
	CreatedAt     time.Time       `json:"created_at"`
}

type ConversationFramePage struct {
	Attachment      ConversationAttachment `json:"attachment"`
	Frames          []ConversationFrame    `json:"frames"`
	ThroughSequence int64                  `json:"through_sequence"`
	HasMore         bool                   `json:"has_more"`
}

// ViewerFramePage is a pushed replay page starting after the named cursor.
type ViewerFramePage struct {
	AfterSequence int64                 `json:"after_sequence"`
	Page          ConversationFramePage `json:"page"`
}

type ConversationHydration struct {
	Attachment ConversationAttachment   `json:"attachment"`
	Transcript Transcript               `json:"transcript"`
	History    *ConversationHistoryPage `json:"history,omitempty"`
	// SnapshotSequence fences subsequent replay. PendingFrames are only for
	// operations not included in completed transcript at this same snapshot.
	SnapshotSequence         int64                    `json:"snapshot_sequence"`
	PendingFrames            []ConversationFrame      `json:"pending_frames"`
	LegacyTranscriptCoverage bool                     `json:"legacy_transcript_coverage"`
	Dispatches               []DispatchStateView      `json:"dispatches"`
	ModelChoice              *ConversationModelChoice `json:"model_choice"`
}

// DispatchJournal is the durable admission and delivery owner. Terminal
// release is composed by MessageStore's receipt commit, never by a timer.
type DispatchJournal interface {
	BeginDispatch(context.Context, SendCommand, Accepted) error
	MarkDispatchStarted(context.Context, OpaqueID) error
	AppendFrame(context.Context, ConversationFrame) (ConversationFrame, error)
	ReadFrames(context.Context, AttachmentCoordinate, int64, int) (ConversationFramePage, error)
	AcknowledgeFrames(context.Context, AttachmentCoordinate, int64) error
	HydrateConversation(context.Context, ConversationHydrateRequest) (ConversationHydration, error)
}

// DispatchActivityReader answers liveness for one exact operation. An
// unavailable observation is an error; callers must never interpret it as
// proof that the operation is absent.
type DispatchActivityReader interface {
	IsOperationActive(context.Context, OpaqueID) (bool, error)
}

// TerminalResultStore atomically retains non-completed result delivery with
// its immutable terminal receipt. Older stores may only retain the receipt.
type TerminalResultStore interface {
	RecordTerminal(context.Context, Receipt, Result) error
}
