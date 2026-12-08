package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
)

func (c *normalComposition) bridgeDeps(ctx context.Context) error {
	w := c.w
	d := c.d
	w.store.SetWorkerRosterProducerOpener(c.producerFactory)
	w.store.SetWorkerRosterDAGRunReader(c.dagStore.ReadWorkerRosterRun)
	c.normal.presence = startAgentPresence(w.ctx, d.configAuthority, w.store, w.surface.Endpoint, w.log)
	c.normal.teams.SetRuntimeReader(func(ctx context.Context, id seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string) {
		return c.normal.presence.observe(ctx, c.normal.authority, id)
	})
	c.normal.deps = bridge.Deps{
		ComputerUse:  w.computer,
		MCPGateway:   c.normal.mcpClients.manager,
		MS365:        newMS365Preset(w.ctx, d, w.log),
		LiveControls: c.normal.authority, HostDiagnostics: d.diagnostics,
		DAGHolds: c.normal.dag, DAG: c.normal.dag, DAGLogs: c.normal.dag,
		Jobs: w.jobs, JobFiles: w.jobFiles, ImageImport: c.normal.imports.Handle, Config: d.configAuthority, Storage: d.configAuthority,
		ProviderAdmin: providerhost.NewAdminReader(d.configAuthority, w.providers, w.log),
		Policy:        c.d.usage, Orphans: w.store, Authority: c.normal.authority, Usage: c.d.usage, UsageHistory: c.d.usage,
		Store: w.store, Conversations: w.store, ConversationPreferences: c.preferences, Journal: w.store, Endpoint: &w.surface.Endpoint,
		GlobalWork:              c.globalWork,
		StateSources:            []bridge.StateSource{w.store},
		StateObserver:           c.normal.stateHub,
		WorkerRoster:            w.store,
		WorkerRosterStop:        w.store,
		ContextCheckpointStatus: w.store, NativeContextStatus: w.store, ContextRollovers: w.store,
		GoalAuthority: c.normal.goals, RoutePools: c.pools, SecureBrowsing: c.identity,
		Pricing: c.normal.pricing, Billing: c.normal.billing,
		Valuation:              usagevaluation.New(c.d.usage, c.normal.pricing, usagevaluation.DefaultComparisonTier),
		SubscriptionComparison: c.economics.subscription,
		GoalEfficiency:         c.economics.efficiency,
		AgentLifecycle:         c.agentLifecycle,
		ChildResultNavigation:  w.store, ChildResultObservations: w.store, ChildResultCaptureRefusals: w.store, ChildResultLabels: w.store,
		ChatFirstPaint: c.normal.browser.chatFirstPaint(),
		ImageNotPresented: func(ctx context.Context, coordinate seam.AttachmentCoordinate, note, digest, cause string) (string, error) {
			return c.normal.authority.QueueImagePresentationNotice(ctx, coordinate, note, digest, cause)
		},
		Lanes: w.lanes, Log: w.log, StageRect: c.normal.browser.StageRect, SecureTextRendered: c.normal.browser.SecureTextRendered,
		WindowControl: windowControlHandler(w.sh), BrowserControl: c.normal.browser.BrowserControl, ClipboardResult: w.acceptShellClipboardResult,
		ShellZoom: c.normal.browser.ShellZoom, ShellFocusObservation: shellFocusObservation(w.sh), ShellPointerDown: c.normal.browser.ShellPointerDown,
		ShellFocusDebugEnabled: shellFocusDebugEnabled(d.configAuthority),
		NativeFilePick:         nativeFilePickHandler(w.sh),
		Teams:                  c.normal.teams,
		Heartbeats:             c.normal.heartbeats,
		Review:                 c.normal.review,
		RunArtifacts:           c.normal.runArtifacts,
		FileOpen:               localFileOpener(d.configAuthority, w.log),
		Artifacts:              artifactService(d.cfg.DataRoot, w.log),
		Alerts:                 c.alertsAuthority,
		RequestTargets:         c.targets,
		OnboardingAPIKey:       c.normal.onboardingAPIKey,
		OnboardingLocal:        c.normal.localModels,
		OnboardingWorkspace:    c.normal.workspaceChooser,
	}
	w.composeBrowserExtensions(d, c.normal.browser, &c.normal.deps)
	c.installStorageSweeper()
	return nil
}

func (c *normalComposition) discordStage(ctx context.Context) error {
	w := c.w
	d := c.d
	if err := c.normal.composeDiscord(w, d); err != nil {
		return fmt.Errorf("compose Discord operator transport: %w", err)
	}
	return nil
}

func (c *normalComposition) stateSources(ctx context.Context) error {
	w := c.w
	d := c.d
	c.normal.deps.AskUser, c.normal.deps.Plan, c.normal.deps.WebMCP = c.questions, c.planService, c.normal.browser.webmcpOperator()
	// Owners of pushed topics (internal/bridge/state_push.go): each reports its own changes once the router publishes.
	c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.questions, c.toastDelivery.store, d.homes.Jobs, c.d.usage, c.normal.authority)
	c.normal.deps.StateSources = append(c.normal.deps.StateSources, d.diagnostics, configStateSource{authority: d.configAuthority})
	c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.normal.mcpClients) // topic mcp.status
	if c.normal.runArtifacts != nil {
		// A run's evidence exports and transcript status change in this process only.
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.normal.runArtifacts)
	}
	if c.normal.browser.webmcp != nil {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.normal.browser.webmcp)
	}
	c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.pools, c.heartbeatStore, c.normal.palaceIndex, c.normal.localModels, c.normal.imports)
	if c.identity != nil {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.identity)
	}
	if chooser, ok := c.normal.workspaceChooser.(bridge.StateSource); ok {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, chooser)
	}
	if w.computer != nil {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, w.computer)
	}
	c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.normal.teams) // topic teams: messages, deliveries, reads, channels (internal/teams/state_push.go)
	// A run's review rows (topic review) and a settled Microsoft 365 sign-in (topic ms365).
	if c.review.store != nil {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, c.review.store)
	}
	if source, ok := c.normal.deps.MS365.(bridge.StateSource); ok {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, source)
	}
	return nil
}

func (c *normalComposition) permissions(ctx context.Context) error {
	w := c.w
	d := c.d
	if err := w.wireNormalPermissions(d, c.normal, c.questions, c.normal.browser); err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) providerAdmin(ctx context.Context) error {
	w := c.w
	d := c.d
	c.palaceSide.applyDeps(&c.normal.deps, c.normal.palace, c.normal.palaceIndex) // every Palace member of Deps, in one place (window_normal_palace.go)
	w.wireNormalProviderAdmin(d, c.normal)
	if installer, ok := c.normal.codexInstall.(bridge.StateSource); ok {
		c.normal.deps.StateSources = append(c.normal.deps.StateSources, installer)
	}
	logPalaceCrosslinkReceipt(c.palaceSide.surfaces, w.log)
	return nil
}

func (c *normalComposition) ready(ctx context.Context) error {
	w := c.w
	d := c.d
	if err := w.finishNormalReady(d, c.normal, c.usageMetadata, c.globalWork); err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) policyParks(ctx context.Context) error {
	w := c.w
	d := c.d
	if err := c.normal.composePolicyParks(w, d, c.toastDelivery.store); err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) receipt(ctx context.Context) error {
	w := c.w
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "message-authority", "bindings", len(c.catalog), "adapters", len(c.adapters), "resolvers", len(c.resolvers), "tools", len(w.registry.Definitions()))
	return nil
}
