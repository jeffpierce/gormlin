package seam

import (
	"context"
	"time"
)

const ChildResultCaptureRefusalSchema = "gormlin.conversation.child-result-capture-refusal.v1"

// ChildResultCaptureRefusal records a permanent failure to qualify one source.
// It is a capture outcome, not a fabricated provider outcome or child result.
type ChildResultCaptureRefusal struct {
	SchemaVersion        string                 `json:"schema_version"`
	RefusalID            OpaqueID               `json:"refusal_id"`
	CommandID            OpaqueID               `json:"command_id"`
	Sequence             int64                  `json:"sequence"`
	ChildWorkOriginID    OpaqueID               `json:"child_work_origin_id"`
	ParentConversationID OpaqueID               `json:"parent_conversation_id"`
	Child                ConversationCoordinate `json:"child"`
	Parent               ConversationCoordinate `json:"parent"`
	Source               ChildResultSource      `json:"source"`
	Decision             string                 `json:"decision"`
	Code                 Code                   `json:"code"`
	CauseType            string                 `json:"cause_type"`
	Cause                string                 `json:"cause"`
	CreatedAt            time.Time              `json:"created_at"`
}

type ChildResultCaptureRefusalRequest struct {
	Endpoint             SurfaceEndpoint `json:"endpoint"`
	ParentConversationID OpaqueID        `json:"parent_conversation_id"`
	AfterSequence        int64           `json:"after_sequence,omitempty"`
	CursorEpoch          OpaqueID        `json:"cursor_epoch,omitempty"`
	Limit                int             `json:"limit,omitempty"`
}

type ChildResultCaptureRefusalPage struct {
	SchemaVersion   string                      `json:"schema_version"`
	Refusals        []ChildResultCaptureRefusal `json:"refusals"`
	ThroughSequence int64                       `json:"through_sequence"`
	CursorEpoch     OpaqueID                    `json:"cursor_epoch"`
	HasMore         bool                        `json:"has_more"`
}

type ChildResultCaptureRefusalReader interface {
	ReadChildResultCaptureRefusals(context.Context, ChildResultCaptureRefusalRequest) (ChildResultCaptureRefusalPage, error)
}

// ChildResultCaptureSettledError tells a caller the refusal is durable and
// terminal. Unwrap preserves the original typed qualification cause.
type ChildResultCaptureSettledError struct {
	RefusalID OpaqueID
	Cause     error
}

func (e ChildResultCaptureSettledError) Error() string {
	return "child result capture refusal settled: " + e.Cause.Error()
}
func (e ChildResultCaptureSettledError) Unwrap() error { return e.Cause }
