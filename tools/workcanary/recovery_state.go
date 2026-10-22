package main

import "github.com/jeffpierce/gormlin/internal/seam"

type recoveryReceipt struct {
	ProviderSession           seam.ProviderSession `json:"provider_session"`
	OriginalOperationID       seam.OpaqueID        `json:"original_operation_id"`
	OriginalResultID          seam.OpaqueID        `json:"original_result_id"`
	OriginalProviderReceiptID seam.OpaqueID        `json:"original_provider_receipt_id"`
	OriginalCaptureReceiptID  seam.OpaqueID        `json:"original_capture_receipt_id"`
	OriginalFailureMarker     bool                 `json:"original_failure_marker"`
	RecoveryEventID           seam.OpaqueID        `json:"recovery_event_id"`
	RecoveryOperationID       seam.OpaqueID        `json:"recovery_operation_id"`
	AdoptionReceiptID         seam.OpaqueID        `json:"adoption_receipt_id"`
	AdoptionCommandID         seam.OpaqueID        `json:"adoption_command_id"`
	PreviewSnapshotID         seam.OpaqueID        `json:"preview_snapshot_id"`
	PreviewObservationID      seam.OpaqueID        `json:"preview_observation_id"`
	RecoveredResultID         seam.OpaqueID        `json:"recovered_result_id"`
	RecoveredReceiptID        seam.OpaqueID        `json:"recovered_receipt_id"`
	PublicationReceiptID      seam.OpaqueID        `json:"publication_receipt_id"`
	ResultFrameID             seam.OpaqueID        `json:"result_frame_id"`
	WakeOriginID              seam.OpaqueID        `json:"wake_origin_id"`
	WakeFrameID               seam.OpaqueID        `json:"wake_frame_id"`
	WakePending               bool                 `json:"wake_pending"`
	ParentUnchanged           bool                 `json:"parent_unchanged"`
	CountsBefore              durableCounts        `json:"counts_before"`
	CountsAfterFailure        durableCounts        `json:"counts_after_failure"`
	CountsAfter               durableCounts        `json:"counts_after"`
}

type savedChildRecovery struct {
	Receipt            recoveryReceipt                `json:"receipt"`
	Parent             seam.ConversationCoordinate    `json:"parent"`
	Child              seam.ConversationCoordinate    `json:"child"`
	ChildOriginID      seam.OpaqueID                  `json:"child_origin_id"`
	Producer           seam.WorkProducerIdentity      `json:"producer"`
	ProducerRevision   int64                          `json:"producer_revision"`
	Binding            seam.WorkBindingIntent         `json:"binding"`
	ConfigRevision     uint64                         `json:"config_revision"`
	OriginalCapture    seam.ChildResultObservation    `json:"original_capture"`
	RecoveredCapture   seam.ChildResultObservation    `json:"recovered_capture"`
	AdoptionRequest    seam.RecoveryAdoptRequest      `json:"adoption_request"`
	AdoptionReply      seam.RecoveryAdoptReply        `json:"adoption_reply"`
	PublicationCommand seam.ChildResultPublishCommand `json:"publication_command"`
}
