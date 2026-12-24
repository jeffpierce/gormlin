package seam

import (
	"context"
	"time"
)

// ContextRolloverStart durably records intent without creating a conversation
// or dispatching a model round. The attachment is the accepted owner surface.
type ContextRolloverStart struct {
	ActiveInput        string                `json:"active_input,omitempty"`
	CommandID          OpaqueID              `json:"command_id"`
	Attachment         AttachmentCoordinate  `json:"attachment"`
	ExpectedHeadID     OpaqueID              `json:"expected_head_id"`
	ExpectedGeneration int                   `json:"expected_generation"`
	Trigger            string                `json:"trigger"`
	SourceDigest       string                `json:"source_digest"`
	SourceOperationID  OpaqueID              `json:"source_operation_id,omitempty"`
	PreparedSession    string                `json:"prepared_session"`
	PreparedHandoff    string                `json:"prepared_handoff"`
	Profile            string                `json:"profile,omitempty"`
	Scope              *PalaceBootstrapScope `json:"scope,omitempty"`
	Writer             WriterStamp           `json:"-"`
}

// ContextRolloverCommit carries durable Palace references and the exact
// bootstrap body already composed by the coordinator; conversation owns no
// Palace writes and performs no provider dispatch.
type ContextRolloverCommit struct {
	CommandID        OpaqueID `json:"command_id"`
	SessionMemoryRef string   `json:"session_memory_ref"`
	HandoffMemoryRef string   `json:"handoff_memory_ref"`
	Bootstrap        string   `json:"bootstrap"`
}

type ContextRollover struct {
	ActiveInput        string                  `json:"active_input,omitempty"`
	CommandID          OpaqueID                `json:"command_id"`
	Phase              string                  `json:"phase"`
	Cause              string                  `json:"cause,omitempty"`
	Trigger            string                  `json:"trigger"`
	SourceDigest       string                  `json:"source_digest"`
	SourceOperationID  OpaqueID                `json:"source_operation_id,omitempty"`
	PreparedSession    string                  `json:"prepared_session,omitempty"`
	PreparedHandoff    string                  `json:"prepared_handoff,omitempty"`
	Profile            string                  `json:"profile,omitempty"`
	Scope              *PalaceBootstrapScope   `json:"scope,omitempty"`
	Writer             WriterStamp             `json:"writer,omitempty"`
	Endpoint           SurfaceEndpoint         `json:"endpoint"`
	AttachmentID       OpaqueID                `json:"attachment_id"`
	AttachmentRevision int64                   `json:"attachment_revision"`
	Predecessor        ConversationCoordinate  `json:"predecessor"`
	Successor          *ConversationCoordinate `json:"successor,omitempty"`
	SessionMemoryRef   string                  `json:"session_memory_ref,omitempty"`
	HandoffMemoryRef   string                  `json:"handoff_memory_ref,omitempty"`
	Bootstrap          string                  `json:"bootstrap,omitempty"`
	CreatedAt          time.Time               `json:"created_at"`
	UpdatedAt          time.Time               `json:"updated_at"`
}

type ContextRolloverStore interface {
	BeginContextRollover(context.Context, ContextRolloverStart) (ContextRollover, error)
	RetainContextRolloverHandoff(context.Context, ContextRolloverCommit) (ContextRollover, error)
	CommitContextRollover(context.Context, OpaqueID) (ContextRollover, error)
	ReadContextSuccessor(context.Context, OpaqueID) (ContextRollover, error)
	ReadContextBootstrap(context.Context, OpaqueID) string
	ListPendingContextRollovers(context.Context) ([]ContextRollover, error)
}

type ContextPredecessorReader interface {
	ReadContextPredecessor(context.Context, OpaqueID) (ContextRollover, error)
}

// MaxHandoffInputBytes bounds the verbatim active text carried outside Palace.
const MaxHandoffInputBytes = 16 << 10
