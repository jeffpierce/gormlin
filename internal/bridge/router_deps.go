package bridge

// router_deps.go — named split of router.go at the DECLARATION boundary, for
// CLAUDE.md's 300-line bound, the same way router_routes.go split it at the
// schema-dispatch boundary. router.go stood at 307 lines once the Claude Code
// setup callbacks joined Deps, of which this declaration was 142.
//
// router.go keeps Attach, PostReady, handle and the three routes it implements
// inline (send, cancel, snapshot); this file is the dependency contract those
// consume, and nothing else. No behaviour change: every field below is the same
// field, with the same type, the same name and the same comment, and every one is
// read-only after Attach returns — Router mutates none of them.

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Deps is everything Attach needs to wire routing. Every field is read-only
// after Attach returns; Router does not mutate any of them.
type Deps struct {
	AskUser                    *askuser.Service
	Permissions                PermissionGrants
	Containers                 ContainerRuntime
	WebMCP                     seam.WebMCPOperator
	Plan                       *plan.Service
	ComputerUse                *computeruse.Service
	MCPGateway                 seam.MCPGateway
	CodexInstall               seam.CodexInstaller
	LiveControls               seam.LiveWorkerControl
	DAG                        seam.DAGControl
	DAGLogs                    seam.DAGLogExporter
	DAGHolds                   seam.DAGHoldControl
	Jobs                       seam.CommandJobs
	JobFiles                   JobFileLifecycle // archive, unarchive, delete of job files (route_job_files.go)
	ImageImport                ImageImportHandler
	Config                     seam.ConfigControl
	RequestTargets             seam.RequestTargetsReader
	ProviderAdmin              seam.ProviderAdminReader
	ModelAdmin                 seam.ProviderModelAdmin
	AccountAdmin               seam.ProviderAccountAdmin
	AccountSignIn              seam.ProviderAccountSignInLauncher
	EnrollmentAdmin            seam.ProviderEnrollmentAdmin
	RouteEnrollmentAdmin       seam.ProviderRouteEnrollmentAdmin
	ModelDiscovery             ModelDiscovery
	Policy                     seam.RequestPolicyReader
	TimePolicy                 seam.TimePolicyReader
	MoneyPolicy                seam.MoneyPolicyReader
	PolicyParks                seam.PolicyParkReader
	PolicyParkRulings          seam.PolicyParkRulingAuthority
	Orphans                    seam.OrphanRecovery
	Conversations              seam.ConversationCatalogStore
	ConversationPreferences    seam.ConversationAgentPreferenceReader
	GlobalWork                 seam.GlobalWorkReader
	WorkerRoster               seam.WorkerRosterReader
	WorkerRosterStop           seam.WorkerRosterStopper
	ContextCheckpointStatus    seam.ContextCheckpointStatusReader
	NativeContextStatus        seam.NativeContextCheckpointStatusReader
	ContextRollovers           seam.ContextRolloverStore
	Journal                    seam.DispatchJournal
	Endpoint                   *seam.SurfaceEndpoint
	Authority                  Authority
	HostDiagnostics            seam.HostDiagnostics
	Store                      seam.MessageStore
	Usage                      seam.UsageReader
	UsageHistory               seam.UsageHistoryReader
	Valuation                  seam.UsageValuator
	Pricing                    seam.PricingAuthority
	Billing                    seam.BillingReader
	SubscriptionComparison     seam.SubscriptionPeriodComparisonAuthority
	ChildResultNavigation      seam.ChildResultNavigationReader
	ChildResultObservations    seam.ChildResultObservationReader
	ChildResultCaptureRefusals seam.ChildResultCaptureRefusalReader
	Lanes                      *Lanes
	Log                        *slog.Logger
	// StageRect consumes gormlin.stage.rect.v1 (w5b; route_stagerect.go).
	StageRect StageRectHandler
	// WindowControl consumes gormlin.window.control.v1 (w1-winroute;
	// route_windowcontrol.go). Nil is a valid, unwired state.
	WindowControl WindowControlHandler
	ShellZoom     ShellZoomHandler
	// BrowserControl consumes gormlin.browser.control.v1. Nil is a valid,
	// unwired state and produces a typed route-unavailable reply.
	BrowserControl        BrowserControlHandler
	ClipboardResult       ClipboardResultHandler
	Teams                 seam.TeamsAuthority
	Heartbeats            seam.HeartbeatControl
	Review                seam.ReviewControl
	RunArtifacts          seam.RunArtifactsControl
	Alerts                seam.AlertsAuthority
	Palace                seam.PalaceStore
	PalaceDatabaseCreator seam.PalaceDatabaseCreator
	PalaceMemory          seam.PalaceMemoryService
	PalaceSemantic        seam.PalaceSemanticService
	// PalaceRecall consumes gormlin.palace.recall.query.v1
	// (route_palace_recall.go). Nil is a valid, unwired state and produces a
	// typed route-unavailable reply rather than an empty recall page.
	PalaceRecall seam.PalaceRecallService
	PalaceIndex  seam.PalaceIndexService
	// PalaceIndexCoverage consumes the query gormlin.palace.index.coverage.v1
	// (route_palace_index.go). Nil is a valid, unwired state and refuses with
	// ERR-ROUTE-UNAVAILABLE, never a zeroed coverage report: "0 embedded" and
	// "could not read the database" are opposite facts
	// (palace-index-coverage.v1.md, Failure).
	PalaceIndexCoverage seam.PalaceIndexCoverageService
	// PalaceMaintenance: nil is unwired and refuses, never an empty audit.
	PalaceMaintenance   seam.PalaceMaintenanceService
	PalaceGraph         seam.PalaceGraphService
	PalaceGraphMutation seam.PalaceGraphMutationService
	// PalaceGraphContext consumes the queries gormlin.palace.graph.context.v1 and
	// gormlin.palace.graph.expand.v1 (route_palace_graph_context.go). It is a
	// separate field from PalaceGraph/PalaceGraphMutation because it is a separate
	// authority: those two are the Store, this is a read-only projection consumer
	// that owns no bytes. Nil is a valid, unwired state and refuses
	// capability-not-wired, never an empty neighborhood.
	PalaceGraphContext seam.PalaceGraphContextService
	// PalaceCrosslink and PalaceCrosslinkMutation consume the three crosslink verbs
	// (route_palace_crosslink.go). They are two fields because the reader and the
	// writer are two authorities — the Store is the ONE writer of crosslink bytes —
	// so a host with only one of them refuses the other's verb and still serves its
	// own, rather than one refusal covering both.
	PalaceCrosslink         seam.PalaceCrosslinkQueryService
	PalaceCrosslinkMutation seam.PalaceCrosslinkMutationService
	// PalaceSimilarity consumes the queries gormlin.palace.similarity.neighbors.v1
	// and .stats.v1 (route_palace_similarity.go). It is its own field because it is
	// its own authority: a read-only vector projection that owns no bytes and writes
	// nothing, not the Store. Nil is a valid, unwired state and refuses
	// capability-not-wired, never an empty neighborhood: "no caller may conclude 'no
	// similar memories' from a snapshot that failed to load"
	// (palace-similarity.v1.md, Failure).
	PalaceSimilarity seam.PalaceSimilarityService
	// PalaceBackup consumes the command gormlin.palace.backup.mutate.v1 and the
	// queries gormlin.palace.backup.list.v1 and .verify.v1
	// (route_palace_backup.go). It is ONE field for all five actions, unlike
	// crosslink's two, because the contract states one authority: "The Store
	// implements the service directly at compile time; no second writer, no
	// alternate copier"
	// (palace-backup.v1.md). Nil is a valid, unwired state and refuses
	// capability-not-wired, never an empty set list — an operator reading an empty
	// list as "no backups taken" when the truth is "this host cannot back up" would
	// believe a recovery path exists that does not.
	PalaceBackup seam.PalaceBackupService
	// GoalAuthority owns durable goal state shared with the primary-agent tools.
	GoalAuthority seam.GoalAuthority
	// GoalEfficiency is the optional human operator authority for explicit,
	// versioned goal comparisons. It does not create or allocate usage evidence.
	GoalEfficiency seam.GoalEfficiencyAuthority
	// DiscordAdmin reads and applies the operator-bound Discord integration.
	// Its endpoint is always the host-stamped endpoint below.
	DiscordAdmin seam.DiscordAdminAuthority
	// DiscordDelivery exposes durable sink receipts and explicit rerouting.
	DiscordDelivery seam.DiscordDeliveryOperator
	// PalaceCitations consumes the query gormlin.palace.citations.query.v1
	// (route_palace_citations.go), which carries all four actions — forward,
	// backlinks, stats and drift — because the contract names one schema and puts
	// the action in the payload. It is its own field because it is its own
	// authority: a read-only projection over memory text that owns no bytes and has
	// no write path, repair or edge mutation at all, not the Store. Nil is a valid,
	// unwired state and refuses capability-not-wired, never an empty posting set:
	// "this projection never concludes 'no citations' from a snapshot that failed to
	// load, and an empty success is distinct from unavailable"
	// (palace-citations.v1.md, Failure).
	PalaceCitations seam.PalaceCitationsService
	// PalaceBootstrap consumes the query gormlin.palace.bootstrap.v1
	// (route_palace_bootstrap.go). It is a query and not a command because
	// bootstrap "writes nothing: no command_id, no CAS fence, no durable receipt"
	// (palace-scoped-bootstrap.v1.md). Nil is a valid, unwired state and refuses
	// capability-not-wired, never an orientation with every arm empty — a surface
	// would render that as a fresh, memoryless session, which is precisely the
	// "first session" conclusion that contract forbids drawing from a source that
	// could not be read.
	PalaceBootstrap seam.PalaceBootstrapService
	// PalaceBootstrapWorkspaceRoot is captured by the host composition; bridge
	// payloads cannot select an arbitrary workspace path.
	PalaceBootstrapWorkspaceRoot string
	OnboardingLocal              seam.OnboardingLocalModels
	OnboardingWorkspace          seam.WorkspaceChooser
	OnboardingAPIKey             seam.OnboardingAPIKey
	// CredentialDiscovery and SourceModels consume the additive machine-fact
	// seams (route_credential_discovery.go). Nil is a valid, unwired state and
	// produces a typed route-unavailable reply.
	CredentialDiscovery seam.CredentialDiscovery
	SourceModels        seam.SourceModels
	// The two Claude Code setup callbacks: installation retains explicit consent,
	// while sign-in is a direct operator launch. Nil is a valid, unwired state that
	// refuses capability-not-wired rather than reporting an action that never ran.
	ClaudeCodeInstall ClaudeCodeInstallHandler
	ClaudeCodeSignIn  ClaudeCodeSignInHandler
	// NativeFilePick consumes gormlin.native.file-pick.v1
	// (route_native_filepick.go): the host opens the running OS's own GUI file
	// chooser so no surface asks anyone to type a path. Nil is a valid, unwired
	// state and produces a capability-not-wired refusal.
	NativeFilePick NativeFilePickHandler
	// ShellFocusObservation is a read-only native focus snapshot requested by
	// the fixed, trusted shell UI diagnostic event. Nil disables the observer.
	ShellFocusObservation ShellFocusObservationHandler
	// ShellFocusDebugEnabled avoids native readback when shell debug is not selected.
	ShellFocusDebugEnabled func() bool
	// BrowserExtensions consumes gormlin.browser.extensions.v1
	// (route_browser_extensions.go) and is subscribed once at Attach so every
	// change Chrome reports reaches the page. Nil refuses capability-not-wired.
	BrowserExtensions seam.BrowserExtensionAuthority
	// BrowserExtensionFolderPick opens the native folder chooser for the
	// extensions panel's pick_folder action.
	BrowserExtensionFolderPick BrowserExtensionFolderPickHandler
}
