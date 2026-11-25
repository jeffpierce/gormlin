package seam

import (
	"context"
	"time"
)

const (
	SchemaRecoveryInspect  = "gormlin.message.recovery.inspect.v1"
	SchemaRecoveryContinue = "gormlin.message.recovery.continue.v1"
)

// Recovery wire definitions are authoritative for the page bridge. Bodies in
// AttemptedInput are user-visible conversation data and must never be logged.
type RecoveryInspectRequest struct {
	ConversationID     OpaqueID `json:"conversation_id"`
	AttemptOperationID OpaqueID `json:"attempt_operation_id,omitempty"`
}

type RecoveryInspectReply struct {
	ConversationID OpaqueID              `json:"conversation_id"`
	HeadID         OpaqueID              `json:"head_id"`
	Generation     int                   `json:"generation"`
	Attempts       []RecoveryAttemptView `json:"attempts"`
	Error          *TypedError           `json:"error,omitempty"`
}

// RecoveryAction is one operator action offered for a saved provider attempt.
type RecoveryAction string

const (
	RecoveryCheckState       RecoveryAction = "check_state"
	RecoveryContinueSaved    RecoveryAction = "continue_saved"
	RecoveryPreviewCompleted RecoveryAction = "preview_completed"
	RecoveryAdoptCompleted   RecoveryAction = "adopt_completed"
	RecoveryStopProvider     RecoveryAction = "stop_provider"
)

type RecoveryAttemptView struct {
	AttemptOperationID OpaqueID              `json:"attempt_operation_id"`
	AttemptCommandID   OpaqueID              `json:"attempt_command_id"`
	Binding            *BindingCoordinate    `json:"binding"`
	RouteModel         *RouteModelCoordinate `json:"route_model,omitempty"`
	AttemptedInput     *Content              `json:"attempted_input"`
	InputAvailable     bool                  `json:"input_available"`
	LocalOutcome       string                `json:"local_outcome"`
	ProviderSession    ProviderSession       `json:"provider_session"`
	ObservationID      OpaqueID              `json:"observation_id"`
	ObservedAt         time.Time             `json:"observed_at"`
	RemoteState        string                `json:"remote_state"`
	RemoteTipTurnID    string                `json:"remote_tip_turn_id"`
	Qualified          bool                  `json:"qualified"`
	ReasonCode         string                `json:"reason_code"`
	Message            string                `json:"message"`
	AvailableActions   []RecoveryAction      `json:"available_actions"`
}

// RecoveryContinueRequest names one saved attempt. The host inspects the
// provider turn itself at the moment of the click, so the page sends no head
// or observation; the host fills HeadID and Generation with the conversation
// head it read, for the receipt and the log.
type RecoveryContinueRequest struct {
	CommandID          OpaqueID `json:"command_id"`
	ConversationID     OpaqueID `json:"conversation_id"`
	AttemptOperationID OpaqueID `json:"attempt_operation_id"`
	HeadID             OpaqueID `json:"-"`
	Generation         int      `json:"-"`
}

type RecoveryContinueReply struct {
	CommandID       OpaqueID            `json:"command_id"`
	RecoveryEventID OpaqueID            `json:"recovery_event_id"`
	Outcome         string              `json:"outcome"`
	ConversationID  OpaqueID            `json:"conversation_id"`
	HeadID          OpaqueID            `json:"head_id"`
	Generation      int                 `json:"generation"`
	Attempt         RecoveryAttemptView `json:"attempt"`
	Error           *TypedError         `json:"error,omitempty"`
}

// AttemptAuthority captures resolved host identity independently of the
// caller's accepted command envelope. No token or auth file material belongs here.
type AttemptAuthority struct {
	AgentDefinition       *AcceptedAgentDefinition `json:"accepted_agent_definition,omitempty"`
	NativeHome            NativeHomeAffinity       `json:"native_home,omitzero"`
	OperationID           OpaqueID                 `json:"operation_id"`
	TraceID               OpaqueID                 `json:"trace_id"`
	ReceiptID             OpaqueID                 `json:"receipt_id"`
	AcceptedAt            time.Time                `json:"accepted_at"`
	Binding               BindingCoordinate        `json:"binding"`
	RouteModel            *RouteModelCoordinate    `json:"route_model,omitempty"`
	CredentialReferenceID CredentialReferenceID    `json:"credential_reference_id"`
	CredentialGeneration  int64                    `json:"credential_generation"`
}

type SavedProviderAttempt struct {
	OperationID    OpaqueID
	ConversationID OpaqueID
	AcceptedHead   OpaqueID
	Command        *SendCommand
	Authority      *AttemptAuthority
	Decision       ContinuationDecision
	Session        ProviderSession
	State          string
	LocalOutcome   string
}

// RecoveryObservation is raw provider evidence. Qualified means exact remote
// identity/tip was read, never that the operator action is authorized.
type RecoveryObservation struct {
	NativeHome         NativeHomeAffinity `json:"native_home,omitzero"`
	ThreadID           string             `json:"thread_id"`
	TurnID             string             `json:"turn_id"`
	TipTurnID          string             `json:"tip_turn_id"`
	State              string             `json:"state"`
	ThreadStatus       string             `json:"thread_status"`
	HistoryMode        string             `json:"history_mode"`
	ReportedTurnStatus string             `json:"reported_turn_status"`
	CompletedAt        *int64             `json:"completed_at"`
	CredentialSource   string             `json:"credential_source"`
	Qualified          bool               `json:"qualified"`
	Reason             string             `json:"reason"`
}

type ProviderRecoveryInspector interface {
	Inspect(context.Context, SavedProviderAttempt, CredentialHandle) RecoveryObservation
}

type RecoveryEvidence struct {
	Attempt      SavedProviderAttempt
	Conversation Conversation
	Observation  RecoveryObservation
	Credential   CredentialHandle
}

type RecoveryClassifier interface {
	ClassifyRecovery(context.Context, RecoveryEvidence) RecoveryAttemptView
}

type RecoveryGrant struct {
	NativeHome       NativeHomeAffinity
	EventID          OpaqueID
	HeadID           OpaqueID
	Generation       int
	Binding          BindingCoordinate
	CredentialSource string
}

type RecoveryStore interface {
	LoadRecoveryAttempts(context.Context, OpaqueID, OpaqueID) ([]SavedProviderAttempt, error)
	SaveRecoveryObservation(context.Context, Conversation, OpaqueID, RecoveryObservation, RecoveryAttemptView) error
	LoadRecoveryAction(context.Context, RecoveryContinueRequest) (*RecoveryContinueReply, error)
	RetireProviderAttempt(context.Context, RecoveryContinueRequest, RecoveryObservation, RecoveryAttemptView) (RecoveryContinueReply, error)
}

type RecoveryAuthority interface {
	InspectRecovery(context.Context, RecoveryInspectRequest) (RecoveryInspectReply, error)
	ContinueRecovery(context.Context, RecoveryContinueRequest) (RecoveryContinueReply, error)
}
