package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/heartbeat"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/mcpresult"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/requesttargets"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsmcpgateway "github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	toolspalacememory "github.com/jeffpierce/gormlin/internal/tools/palacememory"
	toolspalacesemantic "github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
	toolsschedule "github.com/jeffpierce/gormlin/internal/tools/schedule"
	toolsworkercontrol "github.com/jeffpierce/gormlin/internal/tools/workercontrol"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

func (w *windowStartup) composeNormal(ctx context.Context, d windowDeps) (_ *windowNormal, err error) {
	normal := &windowNormal{}
	defer func() {
		if err != nil {
			err = errors.Join(err, normal.closePartial())
		}
	}()
	usageMetadata, err := buildUsageMetadata(d.cfg)
	if err != nil {
		return nil, err
	}
	// The boot-built usage store; runWindow installed its policy admission once.
	usageStore := d.usage
	w.store.SetUsageAttemptSource(usageStore)
	var topology seam.ProviderAdminReader
	var inventory requesttargets.InventoryReader
	if w.providers != nil {
		topology = providerhost.NewAdminReader(d.configAuthority, w.providers, w.log)
		inventory = w.providers.ModelDiscovery
	}
	preferences := conversationModelPreferences{config: d.configAuthority, store: w.store, pools: composeRoutePools(d, w.log)}
	if w.providers != nil {
		preferences.inventory = w.providers.ModelDiscovery
	}
	w.store.SetConversationAgentPreferenceReader(preferences)
	targets := requesttargets.New(d.configAuthority, topology, inventory)
	alertsAuthority, toastDelivery := composeAlerts(d.homes, d.configAuthority, usageStore, targets, w.sh.HWND(), w.sh.TaskbarReady(), w.sh.TaskbarReadyError, w.log)
	normal.alerts = toastDelivery
	// The toast activation route reaches its exact event only now that the authority exists; the relay releases
	// anything it held since boot. Restore is the shell's own window-state path: it activates and displays the
	// HWND, and reports the state Windows read back afterward.
	d.activation.Bind(alertsAuthority, shellActivationFocus(w.sh))
	palace, err := palacestore.Open(ctx, d.cfg.MemoryDatabaseDirectory, d.cfg.MemoryDefaultDatabase, w.log)
	normal.palace = palace
	if err != nil {
		return nil, fmt.Errorf("open private palace store: %w", err)
	}
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		return nil, err
	}
	ensureStandingAgentEntries(ctx, palace, w.log)
	migrateRetiredRoleTools(ctx, palace, w.log)
	goalAuthority := goalstore.NewStore(d.homes, goalruntime.NewTargetResolver(w.store), w.log)
	w.store.SetInboxSourcePolicy(goalAuthority.InboxLifecycleCause)
	goalHost := goalruntime.New(goalAuthority, nil)
	goalHost.SetUsageReader(usageStore)
	goalHost.SetGoalChildAttributionSourceReader(w.store)
	goalHost.SetGoalOperationStateReader(w.store)
	var pricingInventory seam.PricingModelInventory
	if w.providers != nil {
		pricingInventory = w.providers.ModelDiscovery
	}
	prices := newPricingHost(w.ctx, pricingInventory, w.log)
	attachCompatRates(w.providers, prices)
	// The window meter, keyframe and compaction read each model's price line
	// from the same published pricing the cost estimates use.
	contextbudget.SetPriceLineSource(prices, w.log)
	valuator := usagevaluation.New(usageStore, prices, usagevaluation.DefaultComparisonTier)
	usageStore.SetMoneyPolicyValuator(valuator.ValueCapturedAttempts)
	goalHost.SetValuator(valuator)
	economics := composeGoalEconomics(d.homes, usageStore, prices, goalHost, goalAuthority)
	normal.pricing = prices
	goalUsage := newGoalUsageObserver(w.ctx, goalHost, w.surface.Endpoint.PrincipalID, w.log)
	normal.goalUsage = goalUsage
	usageStore.SetAttemptChangeObserver(goalUsage.Notify)
	goalHost.SetAccountingChangeObserver(goalUsage.NotifyGoal)
	// Palace owns agent_def bytes; config retains the elected immutable reference.
	d.configAuthority.SetStandingAgentEntries(palace)
	if err := w.initializeAgentRoutes(ctx); err != nil {
		return nil, err
	}
	palace.ConfigureEmbedding(palacestore.EmbeddingConfig{OllamaURL: d.cfg.MemoryEmbeddingOllamaURL, Model: d.cfg.MemoryEmbeddingModel, KeepAlive: d.cfg.MemoryEmbeddingKeepAlive, TimeoutSeconds: d.cfg.MemoryEmbeddingTimeout})
	palace.SetEmbeddingConfigReader(func(ctx context.Context) (palacestore.EmbeddingConfig, error) {
		snapshot, err := d.configAuthority.Read(ctx)
		cfg := snapshot.Config
		return palacestore.EmbeddingConfig{Revision: snapshot.Revision, OllamaURL: cfg.MemoryEmbeddingOllamaURL, Model: cfg.MemoryEmbeddingModel, KeepAlive: cfg.MemoryEmbeddingKeepAlive, TimeoutSeconds: cfg.MemoryEmbeddingTimeout}, err
	})
	toolspalacememory.Register(w.registry, palace)
	toolspalacesemantic.Register(w.registry, palace)
	palaceIndex := palacestore.NewIndexService(w.ctx, palace)
	palaceSide := composeWindowPalace(w.registry, palace, palaceIndex, d, w.log)
	normal.palaceBootstrap = palaceSide.bootstrap
	globalWork := newGlobalWorkReader(w.store, palaceIndex, w.log)
	attachTrayStatus(w.sh, globalWork)
	localModels := onboardinglocal.New(w.ctx, func(readCtx context.Context) (uint64, string, error) {
		snapshot, readErr := d.configAuthority.Read(readCtx)
		return snapshot.Revision, snapshot.Config.MemoryEmbeddingOllamaURL, readErr
	}, w.log)
	localModels.SetTargetReader(func(readCtx context.Context, bindingID string) (uint64, string, string, error) {
		return resolveLocalModelTarget(readCtx, d.configAuthority, w.providers, bindingID, w.log)
	})
	w.configureEmbeddingSetup(d, localModels)
	catalog := configuredMessageCatalog(d.cfg)
	var adapters map[seam.OpaqueID]seam.ProviderAdapter
	var resolvers map[seam.OpaqueID]seam.CredentialResolver
	if w.providers == nil {
		adapters, resolvers = buildProviderRegistries(d.cfg, w.registry, w.log)
	}
	questions, secretInput := composeAskUser(w.registry)
	planService, pools := composePlan(w.registry, d.configAuthority, w.log), composeRoutingPools(d, w)
	cfg := message.Config{
		PolicyParks:               true,
		SecretInput:               secretInput,
		ReadConversationWorkspace: w.store,
		WorkspaceRoot:             d.workspaceRoot,
		ForegroundJobs:            w.jobs, Jobs: w.jobs,
		ImageObjects: w.objects, MediaObjects: w.objects,
		StandingAgents: d.configAuthority, RoutePools: withRouteCosts(pools, usageStore, valuator),
		GoalExecutions: goalHost, GoalContinuations: goalHost, GoalUsage: goalHost, Goals: goalHost,
		OnGoalTerminal:     goalTerminalObserver(w.ctx, w.store, goalHost, d.configAuthority.Read),
		ReadSkillCatalog:   skillCatalogReader(d.configAuthority),
		ReadConfigRevision: messageConfigRevisionReader(d.configAuthority),
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := d.configAuthority.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		},
		ReadGeneralSettings: func(ctx context.Context) (seam.GeneralSettings, error) {
			view, err := d.configAuthority.ReadConfig(ctx)
			return view.General, err
		},
		Adapters: adapters, Resolvers: resolvers, Catalog: catalog,
		UsageStore: usageStore, UsageMetadata: usageMetadata, Store: w.store, Journal: w.store, LiveControls: w.store,
		Classifier: hostClassifier{}, Tools: w.registry,
		ConfigRevision: seam.ConfigRevisionInt(int64(d.rev.Revision)), ReasoningEffort: d.cfg.ThinkingLevel, MaxTokens: d.cfg.MaxTokens, Temperature: d.cfg.Temperature, Logger: w.log,
	}
	if palace != nil {
		cfg.PersonalDatabases = palace
		cfg.PalaceTurnContext = composePalaceTurnContext(palace, palaceSide.bootstrap, palaceSide.surfaces.recall, w.log)
	}
	if w.providers != nil {
		cfg.Runtime, cfg.ManagedRecovery, cfg.ReadContextWindow, cfg.RecordModelUnavailable, cfg.RecordModelAccepted = w.providers.Runtime, w.providers.ManagedRecovery, makeContextWindowReader(usageStore, w.providers.ModelDiscovery), modelUnavailableRecorder(w.providers.ModelDiscovery), modelAcceptedRecorder(w.providers.ModelDiscovery)
		cfg.ReadModelWindow = makeModelWindowReader(w.providers.ModelDiscovery)
		cfg.ReadRouteModelChoice, cfg.ExplainMissingBinding = routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery), providerhost.MissingBindingExplainer(d.configAuthority, w.providers)
	} else {
		cfg.RecoveryInspectors = buildRecoveryInspectors(d.cfg, w.log)
	}
	contextHost := composeContextControl(&cfg, w.store, palace, palaceSide.bootstrap, w.log)
	authority := message.New(cfg)
	goalHost.SetCanceler(authority)
	goalHost.SetChildStopper(goalChildStopper(w.ctx, w.store, authority, goalHost))
	var goalInventory *modeldiscovery.Authority
	if w.providers != nil {
		goalInventory = w.providers.ModelDiscovery
	}
	goalHost.SetCommandKickoff(goalCommandKickoff(w.ctx, w.store, goalHost, d.configAuthority, goalInventory, w.surface.Endpoint))
	registerGoalTools(w.registry, goalHost, w.store, toastDelivery.store, w.surface.Endpoint, w.log)
	contextHost.register(w.registry, authority)
	contextHost.recover(w.ctx, authority, w.surface.Endpoint)
	configureUsageActivity(w.store, usageStore, authority)
	w.registry.MustMountFamily(tools.JobsFamily, tools.Member{Prefix: "worker_", Def: toolsworkercontrol.Definition(), Handler: toolsworkercontrol.Handler(authority)})
	imports := imageimport.New(w.ctx, w.objects, w.log)
	browser := newBrowserWiring(d.gate, w.sh, w.log)
	var teamsInventory *modeldiscovery.Authority
	if w.providers != nil {
		teamsInventory = w.providers.ModelDiscovery
	}
	teamsHost := composeTeamsAuthority(d.configAuthority, w.store, d.homes, teamsInventory, &w.surface.Endpoint, w.log)
	// Field by field: alerts, palace, pricing, goalUsage and palaceBootstrap were set above and must survive.
	normal.billing, normal.authority, normal.teams, normal.palaceIndex, normal.localModels, normal.imports, normal.browser, normal.goals = newWindowBillingHost(w.ctx, d.homes, d.configAuthority, w.log), authority, teamsHost, palaceIndex, localModels, imports, browser, goalHost
	selectGoalRoute := goalContinuationSelection(d.configAuthority, goalInventory, w.store, w.surface.Endpoint)
	normal.recoverGoals = composeGoalChildJobs(w.ctx, w.jobs, w.store, goalHost, selectGoalRoute, w.surface.Endpoint.PrincipalID, d.standing.StandingAgentID, w.log)
	if w.jobs != nil {
		goalHost.SetChildJobCanceller(goalChildJobCanceller(w.jobs, w.surface.Endpoint))
	}
	normal.mcpClients = newExternalMCPClients(w.ctx, d.configAuthority, w.log)
	mapper := mcpresult.Mapper{Objects: *w.objects}
	toolsmcpgateway.Register(w.registry, toolsmcpgateway.Deps{Gateway: normal.mcpClients.manager, MapResult: mapper.Map, ReadResult: mapper.Read})
	normal.palaceMaint = palaceSide.maintenance
	normal.toolFace = normal.startFace(d, palace, palaceIndex, palaceSide, w.log) // same startToolFace as headless.go
	normal.workspaceChooser, normal.onboardingAPIKey = w.composeWorkspaceChooser(d), w.composeOnboardingAPIKey(d)
	noteNativeAlertStart(w.log, toastDelivery.Start(w.ctx))
	identity := w.startNormalBrowser(d, browser, authority, palace)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	agentLifecycle := w.registerConversationTools(d, authority, goalHost, teamsInventory, palace, teamsHost, toastDelivery.store)
	dagStore, producerFactory, err := w.composeDAGStore(d, pools, authority.IsOperatorWaiting, authority.ResolveWorkspaceSelection)
	if err != nil {
		return nil, err
	}
	if err := registerDAGJobs(w.jobFiles, dagStore); err != nil {
		return nil, err
	}
	goalHost.SetGoalDAGRunReader(dagStore)
	w.store.SetDAGRunCallerReader(dagStore.RunCallerOperation)
	goalUsage.Start() // recovery needs the run reader just wired
	dagStore.SetGoalExecutionReader(goalAuthority)
	authority.SetDAGGoalSourceReader(dagStore)
	w.store.SetDAGWorkerTargetQualifier(dagStore.QualifyWorkerTarget)
	w.store.SetLiveParentRunReader(func(ctx context.Context, id seam.OpaqueID) ([]conversation.LiveParentRun, error) {
		runs, err := dagStore.LiveRunsParentedBy(ctx, id)
		out := make([]conversation.LiveParentRun, 0, len(runs))
		for _, run := range runs {
			out = append(out, conversation.LiveParentRun{Title: run.Title, State: run.State})
		}
		return out, err
	})
	normal.review, normal.runArtifacts, err = w.composeReview(ctx, d, dagStore)
	if err != nil {
		return nil, err
	}
	producerFactory = withReviewFeedbackProducer(producerFactory, normal.review)
	producerFactory = withTeamsDeliveryProducer(producerFactory, normal.teams)
	var heartbeatStore *heartbeat.Store
	normal.heartbeats, heartbeatStore, err = w.composeHeartbeats(ctx, d, authority)
	if err != nil {
		return nil, err
	}
	producerFactory = withHeartbeatProducer(producerFactory, normal.heartbeats)
	w.registry.MustMountFamily(tools.AgentsFamily, tools.Member{Prefix: "schedule_", Def: toolsschedule.Definition(),
		Handler: toolsschedule.Handler(toolsschedule.Config{Lifetime: w.ctx, Control: normal.heartbeats, Endpoint: normal.heartbeats.Endpoint, Log: w.log})})
	normal.dag, err = dagcontrol.New(w.ctx, dagcontrol.Config{Store: dagStore, Conversations: w.store, Messages: authority, Logger: w.log, RefreshRunEvidence: normal.runArtifacts.RefreshRunEvidence})
	if err != nil {
		return nil, err
	}
	goalHost.SetDAGRunStopper(goalDAGRunStopper(normal.dag, w.surface.Endpoint))
	w.registerJobsSystemTools(d, normal, dagStore)
	jobResults, jobPublisher, err := commandJobResults(ctx, w.jobs, w.store)
	if err != nil {
		return nil, err
	}
	w.store.SetPendingJobResultReader(func(ctx context.Context, id seam.OpaqueID) ([]string, error) {
		rows, err := jobResults.PendingJobResults(ctx, 100)
		var jobs []string
		for _, row := range rows {
			if row.Result.Parent.Conversation.ConversationID == id {
				jobs = append(jobs, string(row.Result.Source.JobID))
			}
		}
		return jobs, err
	})
	normal.work, err = workexecution.New(w.ctx, workexecution.Config{JobResults: jobResults, JobPublisher: jobPublisher, Store: w.store, Messages: authority, Endpoint: w.surface.Endpoint, ReadConfig: d.configAuthority.Read, Logger: w.log, OpenProducer: producerFactory, GoalChildren: goalHost})
	if err != nil {
		return nil, err
	}
	normal.presence = startAgentPresence(w.ctx, d.configAuthority, w.store, w.surface.Endpoint, w.log)
	normal.teams.SetRuntimeReader(func(ctx context.Context, id seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string) {
		return normal.presence.observe(ctx, authority, id)
	})
	normal.deps = bridge.Deps{
		ComputerUse:  w.computer,
		MCPGateway:   normal.mcpClients.manager,
		MS365:        newMS365Preset(w.ctx, d, w.log),
		LiveControls: authority, HostDiagnostics: d.diagnostics,
		DAGHolds: normal.dag, DAG: normal.dag, DAGLogs: normal.dag,
		Jobs: w.jobs, JobFiles: w.jobFiles, ImageImport: imports.Handle, Config: d.configAuthority,
		ProviderAdmin: providerhost.NewAdminReader(d.configAuthority, w.providers, w.log),
		Policy:        usageStore, Orphans: w.store, Authority: authority, Usage: usageStore, UsageHistory: usageStore,
		Store: w.store, Conversations: w.store, ConversationPreferences: preferences, Journal: w.store, Endpoint: &w.surface.Endpoint,
		GlobalWork:              globalWork,
		StateSources:            []bridge.StateSource{w.store},
		WorkerRoster:            w.store,
		WorkerRosterStop:        w.store,
		ContextCheckpointStatus: w.store, NativeContextStatus: w.store, ContextRollovers: w.store,
		GoalAuthority: goalHost, RoutePools: pools, SecureBrowsing: identity,
		Pricing: prices, Billing: normal.billing,
		Valuation:              usagevaluation.New(usageStore, prices, usagevaluation.DefaultComparisonTier),
		SubscriptionComparison: economics.subscription,
		GoalEfficiency:         economics.efficiency,
		AgentLifecycle:         agentLifecycle,
		ChildResultNavigation:  w.store, ChildResultObservations: w.store, ChildResultCaptureRefusals: w.store, ChildResultLabels: w.store,
		Lanes: w.lanes, Log: w.log, StageRect: browser.StageRect,
		WindowControl: windowControlHandler(w.sh), BrowserControl: browser.BrowserControl, ClipboardResult: w.acceptShellClipboardResult,
		ShellZoom: browser.ShellZoom, ShellFocusObservation: shellFocusObservation(w.sh), ShellPointerDown: browser.ShellPointerDown,
		ShellFocusDebugEnabled: shellFocusDebugEnabled(d.configAuthority),
		NativeFilePick:         nativeFilePickHandler(w.sh),
		Teams:                  normal.teams,
		Heartbeats:             normal.heartbeats,
		Review:                 normal.review,
		RunArtifacts:           normal.runArtifacts,
		Alerts:                 alertsAuthority,
		RequestTargets:         targets,
		OnboardingAPIKey:       normal.onboardingAPIKey,
		OnboardingLocal:        normal.localModels,
		OnboardingWorkspace:    normal.workspaceChooser,
	}
	w.composeBrowserExtensions(d, browser, &normal.deps)
	if err := normal.composeDiscord(w, d); err != nil {
		return nil, fmt.Errorf("compose Discord operator transport: %w", err)
	}
	normal.deps.AskUser, normal.deps.Plan, normal.deps.WebMCP = questions, planService, browser.webmcpOperator()
	// Owners of pushed topics (internal/bridge/state_push.go): each reports its own changes once the router publishes.
	normal.deps.StateSources = append(normal.deps.StateSources, questions, toastDelivery.store, d.homes.Jobs, usageStore)
	normal.deps.StateSources = append(normal.deps.StateSources, d.diagnostics, configStateSource{authority: d.configAuthority})
	if browser.webmcp != nil {
		normal.deps.StateSources = append(normal.deps.StateSources, browser.webmcp)
	}
	normal.deps.StateSources = append(normal.deps.StateSources, pools, heartbeatStore, palaceIndex, localModels, imports)
	if identity != nil {
		normal.deps.StateSources = append(normal.deps.StateSources, identity)
	}
	if chooser, ok := normal.workspaceChooser.(bridge.StateSource); ok {
		normal.deps.StateSources = append(normal.deps.StateSources, chooser)
	}
	if w.computer != nil {
		normal.deps.StateSources = append(normal.deps.StateSources, w.computer)
	}
	if err := w.wireNormalPermissions(d, normal, questions, browser); err != nil {
		return nil, err
	}
	palaceSide.applyDeps(&normal.deps, palace, normal.palaceIndex) // every Palace member of Deps, in one place (window_normal_palace.go)
	w.wireNormalProviderAdmin(d, normal)
	if installer, ok := normal.codexInstall.(bridge.StateSource); ok {
		normal.deps.StateSources = append(normal.deps.StateSources, installer)
	}
	logPalaceCrosslinkReceipt(palaceSide.surfaces, w.log)
	normal.ready, err = buildHostReady(d, usageMetadata, w.registry.Definitions(), globalWork)
	if err != nil {
		return nil, err
	}
	normal.ready.ImageImportAvailable, normal.ready.ToolFace, normal.ready.ToolFaces = true, toolFaceReadyState(normal.toolFace), toolFaceReadyStates(normal.toolFace)
	normal.ready.Endpoint, normal.ready.StandingRoute, normal.ready.Attachment = &w.surface.Endpoint, &w.surface.Route, &w.surface.Attachment
	if err := normal.composePolicyParks(w, d, toastDelivery.store); err != nil {
		return nil, err
	}
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "message-authority", "bindings", len(catalog), "adapters", len(adapters), "resolvers", len(resolvers), "tools", len(w.registry.Definitions()))
	return normal, nil
}
