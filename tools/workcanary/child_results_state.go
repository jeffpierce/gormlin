package main

import "github.com/jeffpierce/gormlin/internal/seam"

type childCaptureReceipt struct {
	CommandID         seam.OpaqueID `json:"command_id"`
	ResultID          seam.OpaqueID `json:"result_id"`
	ReceiptID         seam.OpaqueID `json:"receipt_id"`
	OriginID          seam.OpaqueID `json:"origin_id"`
	SourceKind        string        `json:"source_kind"`
	SourceOperationID seam.OpaqueID `json:"source_operation_id"`
	SourceReceiptID   seam.OpaqueID `json:"source_receipt_id"`
	Sequence          int64         `json:"sequence"`
}
type childPublicationReceipt struct {
	Captures                []childCaptureReceipt `json:"captures"`
	DuplicateCapture        bool                  `json:"duplicate_capture"`
	ChangedCaptureRefused   bool                  `json:"changed_capture_refused"`
	StalePublicationRefused bool                  `json:"stale_publication_refused"`
	FaultPublicationRefused bool                  `json:"fault_publication_refused"`
	PendingBefore           int                   `json:"pending_before"`
	PendingAfterFault       int                   `json:"pending_after_fault"`
	PendingAfterPublish     int                   `json:"pending_after_publish"`
	Published               bool                  `json:"published"`
	PublicationReceiptID    seam.OpaqueID         `json:"publication_receipt_id,omitempty"`
	ResultFrameID           seam.OpaqueID         `json:"result_frame_id,omitempty"`
	WakeOriginID            seam.OpaqueID         `json:"wake_origin_id,omitempty"`
	DetachRetargetRefused   bool                  `json:"detach_retarget_refused"`
	ParentTurnCompleted     bool                  `json:"parent_turn_completed"`
	ParentTurnOperationID   seam.OpaqueID         `json:"parent_turn_operation_id,omitempty"`
	ParentTurnOriginID      seam.OpaqueID         `json:"parent_turn_origin_id,omitempty"`
	AttachmentReopened      bool                  `json:"attachment_reopened"`
	AckLeftWakePending      bool                  `json:"ack_left_wake_pending"`
	MainMoved               bool                  `json:"main_moved"`
	SuccessorConversationID seam.OpaqueID         `json:"successor_conversation_id,omitempty"`
}
type savedChildResults struct {
	Receipt               childPublicationReceipt        `json:"receipt"`
	Producer              seam.WorkProducerIdentity      `json:"producer"`
	ProducerRevision      int64                          `json:"producer_revision"`
	Parent                seam.ConversationCoordinate    `json:"parent"`
	CurrentParent         seam.ConversationCoordinate    `json:"current_parent"`
	ParentAfter           seam.ConversationCoordinate    `json:"parent_after"`
	FinalCounts           durableCounts                  `json:"final_counts"`
	Binding               seam.WorkBindingIntent         `json:"binding"`
	ConfigRevision        uint64                         `json:"config_revision"`
	Captures              []seam.ChildResultObservation  `json:"captures"`
	PublicationCommand    seam.ChildResultPublishCommand `json:"publication_command"`
	PublicationEndpoint   seam.SurfaceEndpoint           `json:"publication_endpoint"`
	PublicationAttachment *seam.AttachmentCoordinate     `json:"publication_attachment,omitempty"`
	Successor             seam.ConversationCoordinate    `json:"successor"`
	Publication           seam.ChildResultPublication    `json:"publication"`
}
