package seam

import "context"

// ContinuationSnapshot is read atomically with the accepted durable head.
// Receipt is the completed receipt that produced that head, never the latest
// provider receipt by wall-clock time. Pending names unresolved paid attempts.
type ContinuationSnapshot struct {
	NativeContextCheckpoint *NativeContextCheckpoint
	Receipt                 *Receipt
	Pending                 []OpaqueID
	Recovery                *RecoveryGrant
	NativeAbandon           *NativeAbandonContext
	LegacyAgentDefinitions  []NativeAgentDefinitionRef
	LegacyInstructionError  string
}

type CredentialSource interface{ SourceIdentity() string }

type ContinuationDecision struct {
	NativeContextCheckpointID OpaqueID                 `json:"native_context_checkpoint_id,omitempty"`
	NativeCatalogRefresh      *NativeCatalogRefreshRef `json:"native_catalog_refresh,omitempty"`
	NativeHome                NativeHomeAffinity       `json:"native_home,omitzero"`
	Mode                      string                   `json:"mode"`
	Reason                    string                   `json:"reason"`
	SourceHead                OpaqueID                 `json:"source_head"`
	SourceGeneration          int                      `json:"source_generation"`
	SourceReceipt             OpaqueID                 `json:"source_receipt,omitempty"`
	CredentialSource          string                   `json:"credential_source"`
	Session                   *ProviderSession         `json:"session,omitempty"`
	NativeAbandonReceiptID    OpaqueID                 `json:"native_abandon_receipt_id,omitempty"`
	RecoveryEventID           OpaqueID                 `json:"recovery_event_id,omitempty"`
}

const (
	ContinuationEmpty  = "start_empty"
	ContinuationImport = "import_committed_history"
	ContinuationResume = "resume_existing"
)

// RemoteContinuation is provider evidence, not permission to start a turn.
type RemoteContinuation struct {
	ThreadID        string
	TurnID          string
	TurnStatus      string
	TurnCompletedAt *int64
	ThreadStatus    string
	HistoryMode     string
	TipMethod       string
	Complete        bool
	Failure         string
}

type ContinuationEvidence struct {
	NativeCatalogRefresh       *NativeCatalogRefreshRef
	NativeHome                 NativeHomeAffinity `json:"native_home,omitzero"`
	History                    Transcript
	Binding                    BindingCoordinate
	RouteModel                 *RouteModelCoordinate
	Credential                 CredentialHandle
	Decision                   *ContinuationDecision
	Remote                     *RemoteContinuation
	NativeCompactionUnresolved bool `json:"-"`
}

// The outcome classifier owns both initial planning and remote qualification.
type ContinuationClassifier interface {
	DecideContinuation(context.Context, ContinuationEvidence) (ContinuationDecision, *TypedError)
}

type ProviderAttempt struct {
	OperationID OpaqueID
	Command     SendCommand
	Decision    ContinuationDecision
	Session     ProviderSession
	Authority   AttemptAuthority
}

type ContinuationStore interface {
	BeginProviderAttempt(context.Context, ProviderAttempt) error
	ObserveProviderTurn(context.Context, OpaqueID, ProviderSession) error
}

// Host callbacks retain policy and durable-write ownership outside adapters.
type ContinuationControl struct {
	StandingInstructions NativeStandingInstructionState
	LegacyDefinitions    []StandingAgentDefinition
	Decision             ContinuationDecision
	NativeCompaction     *NativeContextCompactionCallbacks
	Authorize            func(context.Context, RemoteContinuation) (ContinuationDecision, *TypedError)
	BeforeTurn           func(context.Context, ContinuationDecision, ProviderSession) error
	ObserveTurn          func(context.Context, ProviderSession) error
}
