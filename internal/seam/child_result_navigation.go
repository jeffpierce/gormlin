package seam

import "context"

// ChildResultNavigationSchema is the host-authorized bridge from a published
// child result to the immutable child coordinates that other authorities read.
const ChildResultNavigationSchema = "gormlin.conversation.child-result-navigation.v1"

type ChildResultNavigationRequest struct {
	Endpoint             SurfaceEndpoint `json:"endpoint"`
	ResultID             OpaqueID        `json:"result_id"`
	ParentConversationID OpaqueID        `json:"parent_conversation_id"`
	ParentMessageID      OpaqueID        `json:"parent_message_id"`
}

type ChildResultNavigation struct {
	SchemaVersion       string                 `json:"schema_version"`
	ResultID            OpaqueID               `json:"result_id"`
	ResultReceiptID     OpaqueID               `json:"result_receipt_id"`
	ChildWorkOriginID   OpaqueID               `json:"child_work_origin_id"`
	Child               ConversationCoordinate `json:"child"`
	Parent              ConversationCoordinate `json:"parent"`
	ParentMessageID     OpaqueID               `json:"parent_message_id"`
	SourceOperationID   OpaqueID               `json:"source_operation_id"`
	SourceReceiptID     OpaqueID               `json:"source_receipt_id"`
	OriginalOperationID OpaqueID               `json:"original_operation_id,omitempty"`
	Publication         ChildResultPublication `json:"publication"`
}

type ChildResultNavigationReader interface {
	ReadChildResultNavigation(context.Context, ChildResultNavigationRequest) (ChildResultNavigation, error)
}

type ChildResultObservationRequest struct {
	Endpoint SurfaceEndpoint `json:"endpoint"`
	ResultID OpaqueID        `json:"result_id"`
	// IncludeRun asks for the child's whole run in Response, read from its
	// transcript. Without it a result whose run is kept there comes back with
	// its final segment only, which is all a list row or preview needs.
	IncludeRun bool `json:"include_run,omitempty"`
}

type ChildResultObservationReader interface {
	ReadChildResultObservation(context.Context, ChildResultObservationRequest) (ChildResultObservation, error)
}

// ChildResultReadRequest is the one page request shape for the child-result
// reads: observation (result_id), navigation (result_id, parent ids) and
// capture refusals (parent_conversation_id, after_sequence, limit). The route
// rejects any field that does not belong to the schema being asked.
type ChildResultReadRequest struct {
	ResultID             OpaqueID `json:"result_id"`
	ParentConversationID OpaqueID `json:"parent_conversation_id,omitempty"`
	ParentMessageID      OpaqueID `json:"parent_message_id,omitempty"`
	AfterSequence        int64    `json:"after_sequence,omitempty"`
	CursorEpoch          OpaqueID `json:"cursor_epoch,omitempty"`
	Limit                int      `json:"limit,omitempty"`
	IncludeRun           bool     `json:"include_run,omitempty"`
}
