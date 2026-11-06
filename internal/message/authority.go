package message

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Sink is the caller-supplied downstream for every wire record one Send
// operation produces.
//
// SEAM GAP, reported for the integrator: seam.StreamSink (ports.go:64-70)
// covers only gormlin.message.stream.v1. It has no port for the acceptance,
// result, or error records this package also emits. Rather than edit seam,
// MessageAuthority asks its caller to satisfy this local superset; the
// stream-only half is exactly seam.StreamSink, so any caller that already
// implements the seam port only has to add three methods to become a Sink.
type Sink interface {
	seam.StreamSink

	// Accepted delivers gormlin.message.accepted.v1, emitted synchronously
	// from Send before it returns.
	Accepted(ev seam.Accepted) error
	// Result delivers gormlin.message.result.v1. Emitted exactly once per
	// operation that reaches dispatch, always, regardless of outcome.
	Result(ev seam.Result) error
	// Error delivers gormlin.message.error.v1 for every non-completed
	// outcome, dispatched or not.
	Error(ev seam.ErrorEvent) error
}

// Catalog resolves a model_binding_id to its full coordinate: account, route,
// vendor model, and execution mode.
//
// SEAM GAP, reported for the integrator: seam.ProviderAdapter exposes only
// BindingID() (ports.go:29), which names a binding but does not carry its
// catalog row. MessageAuthority needs the full seam.BindingCoordinate to fill
// selected_binding (wire-contract.v1.md accepted-event fields) and to detect
// ERR-MODEL-SELECTION-HOLD (a null vendor_model_id). Until the catalog leaf
// exists and seam gains a port for it, the caller supplies this map directly;
// it is intentionally the simplest shape (a static lookup), not a full
// interface, because F01 has no other catalog behavior to abstract yet.
type Catalog map[seam.OpaqueID]seam.BindingCoordinate

// opState is one operation's host-owned lifecycle state.
//
// Ownership: every field is owned by Authority and guarded by Authority.mu,
// EXCEPT cancelFunc, which opState alone calls (Authority.Cancel reads it
// under mu, then calls it after releasing mu, so the context.CancelFunc
// contract — safe to call from any goroutine, any number of times — is what
// keeps that release/call split safe without a second lock).
type opState struct {
	configRevision           seam.ConfigRevision
	permissionTier           seam.ResolvedPermissionTier
	workspaceRoot            string
	workspaceSource          string
	workspaceRevision        int64
	standingAgentID          seam.OpaqueID
	conversationID           seam.OpaqueID
	operationID              seam.OpaqueID
	traceID                  seam.OpaqueID
	commandID                seam.OpaqueID
	binding                  seam.BindingCoordinate
	routeModel               *seam.RouteModelCoordinate
	generalSettings          seam.GeneralSettings
	requestSettings          *seam.ModelRequestSettings
	usageMetadata            seam.UsageBindingMetadata // Immutable attribution selected at acceptance.
	cancelFunc               context.CancelFunc
	cancelCauseFunc          context.CancelCauseFunc
	cancellationCause        CancellationCause
	ownedChildren            map[seam.OpaqueID]*ownedTurnChild
	childStopStarted         bool
	childStopDone            chan struct{}
	childStopCause           CancellationCause
	childStopSummary         ChildStopSummary
	acceptedAt               time.Time
	attemptID                seam.OpaqueID
	journalAdmitted          bool
	contextRolloverID        seam.OpaqueID
	contextCompactionTrigger string
	compaction               *compactionCard // live chat card of a /compact (controlled) turn
	// compactionStoppedNote is the retained account of a /compact the operator
	// stopped; the live card is not kept, so the stopped turn commits this text.
	compactionStoppedNote  string
	forceContextSummary    bool
	goalExecution          *seam.GoalExecutionSnapshot
	goalControlEvents      []seam.GoalControlEvent
	relatedGoalContext     []seam.GoalReferenceContext
	relatedGoalContextRead bool
	goalCaptureErr         error

	dispatchStarted      bool
	cancelRequested      bool
	shutdownCancellation bool
	terminal             bool

	executionActive     bool
	parked              bool
	policyParkID        seam.OpaqueID
	operatorWaitCallID  string
	operatorWaitActive  bool
	operatorWaitRunning bool
	operatorWaitStarted time.Time
	operatorWaitQueue   []*operatorWaitRequest
	hostCalls           int
	hostGate            chan struct{}
	hostCallsChanged    chan struct{}
	ordinary            *ordinaryControlState
	inboxStartItems     []seam.OpaqueID
}

type operatorWaitRequest struct {
	callID string
	ready  chan struct{}
}

// Authority is MessageAuthority: the owner of the eight-step operation
// lifecycle in operation-envelope.v1.md.
//
// Concurrency: mu guards the FIFO, inFlight, lastObserved, and counts — the
// mutable host state Diagnostic and Cancel read without touching a provider
// worker. Each accepted job owns its receipt/result writes; Cancel and
// Diagnostic never call an adapter or the store directly.
type Authority struct {
	workspaceRoot            string
	live                     *liveControlOwner
	runtime                  *providerruntime.Registry
	imageObjects             ImageObjectReader
	mediaObjects             GeneratedMediaWriter
	readConfigRevision       func(context.Context) (seam.ConfigRevision, error)
	readAdmissionConfig      func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error)
	routePools               RoutePoolSource
	readRouteModelChoice     func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError)
	recordModelUnavailable   func(context.Context, seam.OpaqueID, seam.RouteModelCoordinate, int, string) error
	recordModelAccepted      func(context.Context, seam.OpaqueID, seam.RouteModelCoordinate) error
	explainMissingBinding    func(context.Context, seam.OpaqueID) *seam.TypedError
	readGeneralSettings      func(context.Context) (seam.GeneralSettings, error)
	readSkillCatalog         func(context.Context, seam.ConfigRevision) (*seam.SkillCatalog, error)
	workspaceReader          seam.ConversationWorkspaceReader
	journal                  seam.DispatchJournal
	usageStore               seam.UsageWriter
	policyParks              bool
	readContextWindow        func(context.Context, seam.OpaqueID, seam.BindingCoordinate, *seam.RouteModelCoordinate) seam.ContextWindowMeasurement
	readModelWindow          func(context.Context, seam.RouteModelCoordinate) (*seam.UsageModelWindow, string)
	requestContextRollover   func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error)
	finishContextRollover    func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error)
	nativeContextCheckpoints seam.NativeContextCheckpointStore
	usageMetadata            map[seam.OpaqueID]seam.UsageBindingMetadata
	adapters                 map[seam.OpaqueID]seam.ProviderAdapter
	resolvers                map[seam.OpaqueID]seam.CredentialResolver
	catalog                  Catalog
	store                    seam.MessageStore
	classifier               seam.OutcomeClassifier
	recoveryInspectors       map[seam.OpaqueID]seam.ProviderRecoveryInspector
	managedRecovery          seam.ManagedRecoveryResolver
	standingAgents           seam.StandingAgentResolver
	personalDatabases        seam.PalacePersonalDatabaseService
	palaceTurnContext        seam.PalaceTurnContextService
	goalExecutions           seam.GoalExecutionSnapshotAuthority
	dagGoalSources           seam.DAGGoalSourceReader
	goalContinuations        seam.GoalContinuationAuthority
	goalUsage                seam.GoalUsageMembershipWriter
	goals                    seam.GoalAuthority
	onGoalTerminal           func(context.Context, seam.GoalExecutionSnapshot, seam.SendCommand, seam.BindingCoordinate, seam.WorkBindingIntent, *seam.RouteModelCoordinate, seam.Outcome, seam.Code, seam.OpaqueID) error
	recoveryReservations     map[seam.OpaqueID]bool

	parkedWaits     int
	queuedCount     int
	cmdQueue        []*dispatchJob
	cmdWake         chan struct{}
	stopCh          chan struct{}
	configRevision  seam.ConfigRevision
	generalSettings seam.GeneralSettings
	onTerminal      func(seam.OpaqueID)
	// toolRegistry is set once at construction and never mutated; dispatch
	// workers are its readers, so no lock guards it.
	toolRegistry *tools.Registry
	secretInput  seam.SecretInputHandler
	requestPacer *providerPacer

	log *slog.Logger

	mu           sync.Mutex
	stopOnce     sync.Once
	workerWG     sync.WaitGroup
	activeWG     sync.WaitGroup
	admissionWG  sync.WaitGroup
	closing      bool
	inFlight     map[seam.OpaqueID]*opState
	lastObserved *seam.OperationSummary
	counts       map[seam.Outcome]int
	inboxPumps   map[seam.OpaqueID]bool
	inboxRerun   map[seam.OpaqueID]bool
	inboxOwners  map[seam.OpaqueID]seam.AttachmentCoordinate
}

// New starts the FIFO admission scheduler. Call Close to stop it.
func New(cfg Config) *Authority {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	temperature := cfg.Temperature
	if cfg.ReadGeneralSettings == nil && temperature == 0 {
		temperature = 1
	}
	a := &Authority{
		workspaceRoot:            cfg.WorkspaceRoot,
		live:                     newLiveControlOwner(cfg.LiveControls, cfg.ForegroundJobs, cfg.Jobs),
		runtime:                  cfg.Runtime,
		imageObjects:             cfg.ImageObjects,
		mediaObjects:             cfg.MediaObjects,
		readConfigRevision:       cfg.ReadConfigRevision,
		readAdmissionConfig:      cfg.ReadAdmissionConfig,
		readRouteModelChoice:     cfg.ReadRouteModelChoice,
		routePools:               cfg.RoutePools,
		recordModelUnavailable:   cfg.RecordModelUnavailable,
		recordModelAccepted:      cfg.RecordModelAccepted,
		explainMissingBinding:    cfg.ExplainMissingBinding,
		readGeneralSettings:      cfg.ReadGeneralSettings,
		readSkillCatalog:         cfg.ReadSkillCatalog,
		workspaceReader:          cfg.ReadConversationWorkspace,
		journal:                  cfg.Journal,
		usageStore:               cfg.UsageStore,
		policyParks:              cfg.PolicyParks,
		readContextWindow:        cfg.ReadContextWindow,
		readModelWindow:          cfg.ReadModelWindow,
		requestContextRollover:   cfg.RequestContextRollover,
		finishContextRollover:    cfg.FinishContextRollover,
		nativeContextCheckpoints: cfg.NativeContextCheckpoints,
		usageMetadata:            maps.Clone(cfg.UsageMetadata),
		adapters:                 maps.Clone(cfg.Adapters),
		resolvers:                maps.Clone(cfg.Resolvers),
		catalog:                  maps.Clone(cfg.Catalog),
		store:                    cfg.Store,
		classifier:               cfg.Classifier,
		recoveryInspectors:       maps.Clone(cfg.RecoveryInspectors),
		managedRecovery:          cfg.ManagedRecovery,
		toolRegistry:             cfg.Tools,
		secretInput:              cfg.SecretInput,
		requestPacer:             newProviderPacer(250 * time.Millisecond),
		standingAgents:           cfg.StandingAgents,
		personalDatabases:        cfg.PersonalDatabases,
		palaceTurnContext:        cfg.PalaceTurnContext,
		goalExecutions:           cfg.GoalExecutions,
		dagGoalSources:           cfg.DAGGoalSources,
		goalContinuations:        cfg.GoalContinuations,
		goalUsage:                cfg.GoalUsage,
		goals:                    cfg.Goals,
		onGoalTerminal:           cfg.OnGoalTerminal,
		cmdWake:                  make(chan struct{}, 1),
		stopCh:                   make(chan struct{}),
		configRevision:           cfg.ConfigRevision,
		// Static settings (no config reader wired) seed the Access default
		// explicitly, as config.Defaults does; production always wires a reader.
		generalSettings: seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull, MaxTokens: cfg.MaxTokens, ThinkingLevel: cfg.ReasoningEffort, Temperature: temperature},
		onTerminal:      cfg.OnTerminal,
		log:             logger,
		inFlight:        make(map[seam.OpaqueID]*opState),
		counts:          make(map[seam.Outcome]int),
	}
	a.workerWG.Add(1)
	go a.dispatchLoop()
	return a
}

// Close stops admission, requests shutdown cancellation and waits for workers.
// Repeated Close calls are safe.
func (a *Authority) Close() {
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	a.admissionWG.Wait()
	a.requestShutdownCancellation()
	a.stopOnce.Do(func() { close(a.stopCh) })
	a.workerWG.Wait()
	a.activeWG.Wait()
	if a.live != nil {
		a.live.controlWG.Wait()
	}
}

// Counts returns per-outcome terminal counters.
func (a *Authority) Counts() map[seam.Outcome]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[seam.Outcome]int, len(a.counts))
	for k, v := range a.counts {
		out[k] = v
	}
	return out
}

func (a *Authority) logWith(operationID, traceID seam.OpaqueID) *slog.Logger {
	return a.log.With(seam.LogKeyModule, string(seam.ModuleMessage),
		seam.LogKeyOperationID, string(operationID), seam.LogKeyTraceID, string(traceID))
}
