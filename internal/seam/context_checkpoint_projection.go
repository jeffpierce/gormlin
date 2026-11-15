package seam

import "context"

// ContextCheckpointProjectionReader supplies an idle, detached prompt projection.
// It requires and rechecks the exact current coordinate, sharing checkpoint
// eligibility with the accepted-dispatch reader. It cannot save or admit work.
// Nil, nil means no eligible checkpoint, not an unavailable checkpoint read.
type ContextCheckpointProjectionReader interface {
	ReadContextCheckpointProjection(context.Context, ConversationCoordinate) (*ContextCheckpoint, error)
}

type ContextRequestEstimateReason string

const (
	ContextEstimateTargetUnavailable        ContextRequestEstimateReason = "estimate_target_unavailable"
	ContextEstimateCoordinateChanged        ContextRequestEstimateReason = "estimate_coordinate_changed"
	ContextEstimateActiveOperation          ContextRequestEstimateReason = "estimate_active_operation"
	ContextEstimateNativeContextUnavailable ContextRequestEstimateReason = "estimate_native_context_unavailable"
	ContextEstimateCheckpointUnavailable    ContextRequestEstimateReason = "estimate_checkpoint_unavailable"
	ContextEstimateConfigurationChanged     ContextRequestEstimateReason = "estimate_configuration_changed"
	ContextEstimatePreparationUnavailable   ContextRequestEstimateReason = "estimate_preparation_unavailable"
)

// ContextRequestEstimateUnavailableError carries a closed, body-free reason.
// Cancellation and deadlines retain their standard context errors instead.
type ContextRequestEstimateUnavailableError struct {
	Reason ContextRequestEstimateReason
}

func (e ContextRequestEstimateUnavailableError) Error() string { return string(e.Reason) }
