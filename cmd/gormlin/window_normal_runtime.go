package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/mcpresult"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsmcpgateway "github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	toolsworkercontrol "github.com/jeffpierce/gormlin/internal/tools/workercontrol"
)

func (c *normalComposition) runtime(ctx context.Context) error {
	w := c.w
	d := c.d
	c.normal.palaceIndex, c.palaceSide = w.configureNormalPalace(d, c.normal, c.normal.palace)
	c.globalWork = newGlobalWorkReader(w.store, c.normal.palaceIndex, w.log)
	attachTrayStatus(w.ctx, w.sh, c.globalWork, c.normal.stateHub)
	c.normal.localModels = w.composeNormalLocalModels(d)
	c.catalog = configuredMessageCatalog(d.cfg)
	if w.providers == nil {
		c.adapters, c.resolvers = buildProviderRegistries(d.cfg, w.registry, w.log)
	}
	var secretInput seam.SecretInputHandler
	c.questions, secretInput = composeAskUser(w.registry)
	c.planService, c.pools = composePlan(w.registry, d.configAuthority, w.log), composeRoutingPools(d, w)
	cfg := message.Config{
		PolicyParks:               true,
		SecretInput:               secretInput,
		ReadConversationWorkspace: w.store,
		WorkspaceRoot:             d.workspaceRoot,
		ForegroundJobs:            w.jobs, Jobs: w.jobs,
		ImageObjects: w.objects, MediaObjects: w.objects,
		StandingAgents: d.configAuthority, RoutePools: withRouteCosts(c.pools, c.d.usage, c.valuator),
		GoalExecutions: c.normal.goals, GoalContinuations: c.normal.goals, GoalUsage: c.normal.goals, Goals: c.normal.goals,
		OnGoalTerminal:     goalTerminalObserver(w.ctx, w.store, c.normal.goals, d.configAuthority.Read),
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
		Adapters: c.adapters, Resolvers: c.resolvers, Catalog: c.catalog,
		UsageStore: c.d.usage, UsageMetadata: c.usageMetadata, Store: w.store, Journal: w.store, LiveControls: w.store,
		Classifier: hostClassifier{}, Tools: w.registry,
		ConfigRevision: seam.ConfigRevisionInt(int64(d.rev.Revision)), ReasoningEffort: d.cfg.ThinkingLevel, MaxTokens: d.cfg.MaxTokens, Temperature: d.cfg.Temperature, Logger: w.log,
	}
	if c.normal.palace != nil {
		cfg.PersonalDatabases = c.normal.palace
		cfg.PalaceTurnContext = composePalaceTurnContext(c.normal.palace, c.palaceSide.bootstrap, c.palaceSide.surfaces.recall, w.log)
	}
	if w.providers != nil {
		cfg.Runtime, cfg.ManagedRecovery, cfg.ReadContextWindow, cfg.RecordModelUnavailable, cfg.RecordModelAccepted = w.providers.Runtime, w.providers.ManagedRecovery, makeContextWindowReader(c.d.usage, w.providers.ModelDiscovery), modelUnavailableRecorder(w.providers.ModelDiscovery), modelAcceptedRecorder(w.providers.ModelDiscovery)
		cfg.ReadModelWindow = makeModelWindowReader(w.providers.ModelDiscovery)
		cfg.ReadRouteModelChoice, cfg.ExplainMissingBinding = routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery), providerhost.MissingBindingExplainer(d.configAuthority, w.providers)
	} else {
		cfg.RecoveryInspectors = buildRecoveryInspectors(d.cfg, w.log)
	}
	contextHost := composeContextControl(&cfg, w.store, c.normal.palace, c.palaceSide.bootstrap, w.log)
	c.normal.authority = message.New(cfg)
	c.normal.goals.SetCanceler(c.normal.authority)
	c.normal.goals.SetChildStopper(goalChildStopper(w.ctx, w.store, c.normal.authority, c.normal.goals))
	var goalInventory *modeldiscovery.Authority
	if w.providers != nil {
		goalInventory = w.providers.ModelDiscovery
	}
	c.normal.goals.SetCommandKickoff(goalCommandKickoff(w.ctx, w.store, c.normal.goals, d.configAuthority, goalInventory, w.surface.Endpoint))
	registerGoalTools(w.registry, c.normal.goals, w.store, c.toastDelivery.store, w.surface.Endpoint, w.log)
	contextHost.register(w.registry, c.normal.authority)
	contextHost.recover(w.ctx, c.normal.authority, w.surface.Endpoint, w.log)
	configureUsageActivity(w.store, c.d.usage, c.normal.authority)
	w.registry.MustMountFamily(tools.JobsFamily, tools.Member{Prefix: "worker_", Def: toolsworkercontrol.Definition(), Handler: toolsworkercontrol.Handler(c.normal.authority)})
	c.normal.imports = imageimport.New(w.ctx, w.objects, w.log)
	c.normal.browser = newBrowserWiring(d.gate, w.sh, w.log)
	var teamsInventory *modeldiscovery.Authority
	if w.providers != nil {
		teamsInventory = w.providers.ModelDiscovery
	}
	c.normal.teams = composeTeamsAuthority(d.configAuthority, w.store, d.homes, teamsInventory, &w.surface.Endpoint, w.log)
	c.normal.billing = newWindowBillingHost(w.ctx, d.homes, d.configAuthority, w.log)
	selectGoalRoute := goalContinuationSelection(d.configAuthority, goalInventory, w.store, w.surface.Endpoint)
	c.normal.recoverGoals, c.normal.retryChildWakes, c.normal.childWakeRetry = composeGoalChildJobs(w.ctx, w.jobs, w.store, c.normal.goals, selectGoalRoute, w.surface.Endpoint.PrincipalID, d.standing.StandingAgentID, w.log)
	goalRuntime, lifetime, conversations := c.normal.goals, w.ctx, w.store
	c.normal.checkInGoals = func(ctx context.Context) error {
		_, err := goalRuntime.CheckInOnParkedGoals(ctx, lifetime, conversations, seam.GoalCheckInInterval, selectGoalRoute)
		return err
	}
	goalStore := c.goalAuthority
	c.normal.goalCheckInDue = func(ctx context.Context) (time.Time, bool, error) {
		return goalStore.NextCheckIn(ctx, seam.GoalCheckInInterval)
	}
	if c.normal.goalChanges == nil {
		c.normal.goalChanges = goalStore.Subscribe()
	}
	if w.jobs != nil {
		c.normal.goals.SetChildJobCanceller(goalChildJobCanceller(w.jobs, w.surface.Endpoint))
	}
	c.normal.mcpClients = newExternalMCPClients(w.ctx, d.configAuthority, w.log)
	c.normal.mcpClients.answerServerRequests(c.questions, d.workspaceRoot)
	mapper := mcpresult.Mapper{Objects: *w.objects}
	toolsmcpgateway.Register(w.registry, toolsmcpgateway.Deps{Gateway: c.normal.mcpClients.manager, MapResult: mapper.Map, ReadResult: mapper.Read,
		Config: d.configAuthority, Log: w.log})
	c.normal.palaceMaint = c.palaceSide.maintenance
	c.normal.toolFace = c.normal.startFace(d, c.normal.palace, c.normal.palaceIndex, c.palaceSide, w.log) // same startToolFace as headless.go
	c.normal.workspaceChooser, c.normal.onboardingAPIKey = w.composeWorkspaceChooser(d), w.composeOnboardingAPIKey(d)
	c.toastDelivery.watchSources(w.ctx, c.normal.stateHub, w.sh)
	noteNativeAlertStart(w.log, c.toastDelivery.Start(w.ctx))
	c.identity = w.configureNormalBrowser(d, c.normal.browser, c.normal.authority, c.normal.palace)
	return nil
}

func (c *normalComposition) browser(ctx context.Context) error {
	w := c.w
	d := c.d
	if err := c.normal.browser.StartAttempt(ctx, w.ctx, w.registry, d.cfg.DataRoot, string(d.standing.ConversationID), d.cfg.BrowserHomepage); err != nil {
		return err
	}
	d.activation.BindBrowser(c.normal.browser.openExternalURL)
	return nil
}

func (c *normalComposition) conversationTools(ctx context.Context) error {
	w := c.w
	d := c.d
	var teamsInventory *modeldiscovery.Authority
	if w.providers != nil {
		teamsInventory = w.providers.ModelDiscovery
	}
	c.agentLifecycle = w.registerConversationTools(d, c.normal.authority, c.normal.goals, teamsInventory, c.normal.palace, c.normal.teams, c.toastDelivery.store)
	return nil
}
