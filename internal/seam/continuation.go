package seam

import "context"

// ContinuationSnapshot is read atomically with the accepted durable head.
// Receipt is the native session line the next native turn continues from:
// the head's own line when it names a started provider turn, whatever that
// turn's outcome, otherwise the newest earlier line that does (ThreadSource
// then says which). It is never the latest provider receipt by wall-clock
// time. Pending names unresolved paid attempts.
type ContinuationSnapshot struct {
	// ContextHandoff is set when a controlled compaction's handoff replaced
	// the history up to and including the turn Receipt names: that thread
	// holds the old context, so the next native turn starts a new one.
	ContextHandoff          *ContextHandoffMark
	NativeContextCheckpoint *NativeContextCheckpoint
	Receipt                 *Receipt
	ThreadSource            *ContinuationThreadSource
	Pending                 []OpaqueID
	Recovery                *RecoveryGrant
	NativeAbandon           *NativeAbandonContext
}

// ContextHandoffMark names the handoff checkpoint a chat continues from.
type ContextHandoffMark struct {
	CommandID         OpaqueID
	CheckpointID      OpaqueID
	CoveredHeadID     OpaqueID
	CoveredGeneration int
}

// ContinuationThreadSource says that Receipt came from an earlier head's line,
// because the snapshot head's own lines name no started provider turn. Later
// lists every head committed after that line's head, oldest first.
type ContinuationThreadSource struct {
	HeadID     OpaqueID
	Generation int
	Later      []ContinuationLaterTurn
}

// ContinuationLaterTurn is one head committed after the line's head: the
// route that committed it (nil when no turn result names one) and whether it
// left a native session line that names no started provider turn.
type ContinuationLaterTurn struct {
	HeadID      OpaqueID
	Generation  int
	OperationID OpaqueID
	Outcome     Outcome
	Binding     *BindingCoordinate
	RouteModel  *RouteModelCoordinate
	NativeLine  bool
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
	NativeCatalogRefresh *NativeCatalogRefreshRef
	NativeHome           NativeHomeAffinity `json:"native_home,omitzero"`
	History              Transcript
	Binding              BindingCoordinate
	RouteModel           *RouteModelCoordinate
	Credential           CredentialHandle
	Decision             *ContinuationDecision
	Remote               *RemoteContinuation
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
	Decision             ContinuationDecision
	NativeCompaction     *NativeContextCompactionCallbacks
	Authorize            func(context.Context, RemoteContinuation) (ContinuationDecision, *TypedError)
	BeforeTurn           func(context.Context, ContinuationDecision, ProviderSession) error
	ObserveTurn          func(context.Context, ProviderSession) error
}
