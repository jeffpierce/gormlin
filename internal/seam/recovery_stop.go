package seam

import (
	"context"
	"time"
)

const SchemaRecoveryStop = "gormlin.message.recovery.stop.v1"

// RecoveryStopRequest names one saved attempt. The host fills HeadID and
// Generation for result and receipt context.
type RecoveryStopRequest struct {
	CommandID          OpaqueID `json:"command_id"`
	ConversationID     OpaqueID `json:"conversation_id"`
	AttemptOperationID OpaqueID `json:"attempt_operation_id"`
	HeadID             OpaqueID `json:"-"`
	Generation         int      `json:"-"`
}

type RecoveryStopReply struct {
	CommandID             OpaqueID            `json:"command_id"`
	RecoveryEventID       OpaqueID            `json:"recovery_event_id"`
	StopOperationID       OpaqueID            `json:"stop_operation_id"`
	Outcome               string              `json:"outcome"`
	ConversationID        OpaqueID            `json:"conversation_id"`
	HeadID                OpaqueID            `json:"head_id"`
	Generation            int                 `json:"generation"`
	InterruptRequested    bool                `json:"interrupt_requested"`
	InterruptAcknowledged bool                `json:"interrupt_acknowledged"`
	TerminalNotification  bool                `json:"terminal_notification"`
	Attempt               RecoveryAttemptView `json:"attempt"`
	Error                 *TypedError         `json:"error,omitempty"`
}

// The conversation store records the intent and the interrupt request for the
// life of the host process. A repeated Stop can interrupt the same turn again.
type RecoveryStopIntent struct {
	Request           RecoveryStopRequest
	OperationID       OpaqueID
	TraceID           OpaqueID
	CreatedAt         time.Time
	Session           ProviderSession
	CredentialSource  string
	InterruptReserved bool
	Reply             *RecoveryStopReply
}

type ProviderStopResult struct {
	Observation           RecoveryObservation
	InterruptRequested    bool
	InterruptAcknowledged bool
	TerminalNotification  bool
	Reason                string
}

type ProviderRecoveryStopper interface {
	// BeforeInterrupt rechecks the attempt and records the request before the RPC.
	StopRetained(context.Context, SavedProviderAttempt, CredentialHandle, bool, func(context.Context) error) ProviderStopResult
}

type RecoveryStopClassifier interface {
	ClassifyRecoveryStop(context.Context, RecoveryEvidence) *TypedError
}

type RecoveryStopStore interface {
	LoadRecoveryStop(context.Context, OpaqueID) (*RecoveryStopIntent, error)
	BeginRecoveryStop(context.Context, RecoveryStopIntent) (RecoveryStopIntent, error)
	ReserveRecoveryInterrupt(context.Context, OpaqueID) error
	FinishRecoveryStop(context.Context, RecoveryStopIntent, RecoveryObservation, RecoveryStopReply) (RecoveryStopReply, error)
}

type RecoveryStopAuthority interface {
	StopRecovery(context.Context, RecoveryStopRequest) (RecoveryStopReply, error)
}
