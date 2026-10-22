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
}

type ChildResultObservationReader interface {
	ReadChildResultObservation(context.Context, ChildResultObservationRequest) (ChildResultObservation, error)
}
