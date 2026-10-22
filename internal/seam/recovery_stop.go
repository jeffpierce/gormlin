package seam

import (
	"context"
	"time"
)

const SchemaRecoveryStop = "gormlin.message.recovery.stop.v1"

type RecoveryStopRequest = RecoveryContinueRequest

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

// Intent is durable before attachment/interrupt. InterruptReserved is persisted
// immediately before effect; an uncertain reservation is never replayed.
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
	// allowInterrupt is false after any unresolved reserved interrupt for the
	// attempt. BeforeInterrupt must persist a reservation before the RPC.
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
