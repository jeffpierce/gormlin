export const Schema = {
  ReviewQuery: 'gormlin.review.query.v1',
  ReviewCommand: 'gormlin.review.command.v1',
  MessageSend: 'gormlin.message.send.v1', MessageCancel: 'gormlin.message.cancel.v1',
  HostDiagnostics: 'gormlin.diagnostic.host.v1', TranscriptLoad: 'gormlin.transcript.load.v1', ChildResultNavigation: 'gormlin.conversation.child-result-navigation.v1', ChildResultObservation: 'gormlin.conversation.child-result-observation.v1', ChildResultCaptureRefusals: 'gormlin.conversation.child-result-capture-refusal.v1',
  MCPStatus: 'gormlin.mcp.status.v1', MCPControl: 'gormlin.mcp.control.v1', MCPCatalog: 'gormlin.mcp.catalog.v1',
  UIEvent: 'gormlin.ui.event.v1', StartupStatus: 'gormlin.startup.state.v1',
  MessageAccepted: 'gormlin.message.accepted.v1', MessageStream: 'gormlin.message.stream.v1',
  MessageResult: 'gormlin.message.result.v1', MessageError: 'gormlin.message.error.v1',
  HostReady: 'gormlin.host.ready.v1', BridgeError: 'gormlin.bridge.error.v1',
  // Wave-5b browser panel (f01-w5b-browser.toon:355): StageRect page->host,
  // BrowserState host->page. Not yet in envelope.go's schemaTable (join's job).
  StageRect: 'gormlin.stage.rect.v1', BrowserState: 'gormlin.browser.state.v1',
  // w1-winroute: titlebar window-chrome command (page->host, command lane),
  // reply carries the observed post-action state (internal/bridge/route_windowcontrol.go).
  WindowControl: 'gormlin.window.control.v1',
  ShellZoom: 'gormlin.shell.zoom.v1',
  ComputerUse: 'gormlin.computer-use.v1',
  BrowserControl: 'gormlin.browser.control.v1', RecoveryInspect: 'gormlin.message.recovery.inspect.v1', RecoveryContinue: 'gormlin.message.recovery.continue.v1',
  RecoveryPreview: 'gormlin.message.recovery.preview.v1', RecoveryAdopt: 'gormlin.message.recovery.adopt.v1',
  RecoveryStop: 'gormlin.message.recovery.stop.v1',
  UsageSummary: 'gormlin.usage.summary.v1',
  UsageHistory: 'gormlin.usage.history.v1',
  BillingReport: 'gormlin.billing.report.v1',
  PricingStatus: 'gormlin.pricing.status.v1', PricingRead: 'gormlin.pricing.read.v1',
  PricingRefresh: 'gormlin.pricing.refresh.v1', PricingRecalculate: 'gormlin.pricing.recalculate.v1',
  SubscriptionChargeRecord: 'gormlin.subscription.charge.record.v1',
  SubscriptionChargeHistory: 'gormlin.subscription.charge.history.v1',
  SubscriptionPeriodCompare: 'gormlin.subscription.period.compare.v1',
  ConfigRead: 'gormlin.config.read.v1', ConfigApply: 'gormlin.config.apply.v1',
  ConfigFileStatus: 'gormlin.config.file.status.v1',
  ClipboardRequest: 'gormlin.clipboard.request.v1', ClipboardResult: 'gormlin.clipboard.result.v1',
  ClipboardOutcome: 'gormlin.clipboard.outcome.v1',
  ShellContextMenuCommand: 'shell.context_menu.command',
  ShellContextMenuNotice: 'shell.context_menu.notice',
  RequestPolicySummary: 'gormlin.policy.summary.v1',
  TimePolicySummary: 'gormlin.time_policy.summary.v1',
  MoneyPolicySummary: 'gormlin.money_policy.summary.v1',
  PolicyParksRead: 'gormlin.policy_parks.read.v1', PolicyParkRule: 'gormlin.policy_park.rule.v1',
  RequestTargetsRead: 'gormlin.request-targets.read.v1',
  ConversationCatalog: 'gormlin.conversation.catalog.v1',
  ConversationNew: 'gormlin.conversation.new.v1',
  ConversationRename: 'gormlin.conversation.rename.v1',
  AgentConversationNew: 'gormlin.conversation.agent_new.v1',
  ConversationResume: 'gormlin.conversation.resume.v1',
  ConversationPromote: 'gormlin.conversation.promote.v1',
  ConversationDetach: 'gormlin.conversation.detach.v1',
  ConversationDuplicate: 'gormlin.conversation.duplicate.v1',
  ConversationTabPreference: 'gormlin.conversation.tab-preference.v1',
  ConversationModelChoice: 'gormlin.conversation.model_choice.v1',
  GlobalWork: 'gormlin.global-work.query.v1',
  ContextStatus: 'gormlin.context.status.v1',
  ConversationHydrate: 'gormlin.conversation.hydrate.v1',
  ConversationFrames: 'gormlin.conversation.frames.v1',
  ConversationAck: 'gormlin.conversation.ack.v1',
  NativeCatalog: 'gormlin.conversation.native_catalog.v1',
  NativeRefresh: 'gormlin.conversation.native_refresh.v1',
  DAGQuery: 'gormlin.dag.query.v1', DAGCreate: 'gormlin.dag.create.v1', DAGControl: 'gormlin.dag.control.v1',
  DAGSnapshot: 'gormlin.dag.snapshot.v1', DAGMutation: 'gormlin.dag.mutation.v1',
  DAGLogExport: 'gormlin.dag.log.export.v1', DAGLogExported: 'gormlin.dag.log.exported.v1',
  DAGHoldRuling: 'gormlin.dag.hold.ruling.v1', DAGHoldMutation: 'gormlin.dag.hold.mutation.v1',
  OrphanInspect: 'gormlin.conversation.orphan-inspect.v1', OrphanRelease: 'gormlin.conversation.orphan-release.v1',
  OrphanReleased: 'gormlin.conversation.orphan-released.v1', NativeOrphanAbandon: 'gormlin.conversation.native-orphan-abandon.v1',
  NativeOrphanAbandoned: 'gormlin.conversation.native-orphan-abandoned.v1',
  LiveControlQuery: 'gormlin.worker.control.query.v1', LiveControlCommand: 'gormlin.worker.control.command.v1',
  LiveControlRead: 'gormlin.worker.control.read.v1', LiveControlHistory: 'gormlin.worker.control.history.v1',
  WorkerRoster: 'gormlin.worker.roster.read.v1',
  ImageImport: 'gormlin.image.import.v1',
  JobsList: 'gormlin.jobs.list.v1', JobsStatus: 'gormlin.jobs.status.v1',
  JobsOutput: 'gormlin.jobs.output.v1', JobsCancel: 'gormlin.jobs.cancel.v1',
  JobsArchive: 'gormlin.jobs.archive.v1', JobsUnarchive: 'gormlin.jobs.unarchive.v1', JobsDelete: 'gormlin.jobs.delete.v1', JobsArchived: 'gormlin.jobs.archived.v1',
  TeamsRead: 'gormlin.teams.read.v1', TeamsSend: 'gormlin.teams.send.v1', TeamsMarkRead: 'gormlin.teams.mark-read.v1', TeamsRecover: 'gormlin.teams.recover.v1',
  TeamsChannelsList: 'gormlin.teams.channels.list.v1', TeamsChannelsManage: 'gormlin.teams.channels.manage.v1',
  AlertsRead: 'gormlin.alerts.read.v1', AlertsApply: 'gormlin.alerts.apply.v1',
  GoalsRead: 'gormlin.goals.read.v1', GoalsApply: 'gormlin.goals.apply.v1',
  GoalEfficiencyRubric: 'gormlin.goals.efficiency.rubric.v1',
  GoalEfficiencyAcceptance: 'gormlin.goals.efficiency.acceptance.v1',
  GoalEfficiencyAssess: 'gormlin.goals.efficiency.assess.v1',
  GoalEfficiencyHistory: 'gormlin.goals.efficiency.history.v1',
  DiscordAdminRead: 'gormlin.discord.admin.read.v1',
  DiscordAdminApply: 'gormlin.discord.admin.apply.v1',
  DiscordDeliveryHistory: 'gormlin.discord.delivery.history.v1',
  DiscordDeliveryReroute: 'gormlin.discord.delivery.reroute.v1',
  // Additive onboarding/Admin machine-fact seams: the host reports what this
  // machine has (contracts/catalog/credential-discovery.v1.md) and lists a
  // discovered source's models (contracts/catalog/source-models.v1.md), so no
  // surface asks for an env var name, server address, exe path or model ID.
  CredentialDiscovery: 'gormlin.credential-discovery.v1', SourceModels: 'gormlin.source-models.v1',
  // Opens the native OS GUI file picker so a person can point Codex discovery
  // at a different executable (contracts/catalog/credential-discovery.v1.md's
  // 2026-09-21 "Known-location search and operator override" ruling); reply
  // carries a discovery-shaped row, never a page-supplied path.
  NativeFilePick: 'gormlin.native.file-pick.v1',
  // The Claude subscription lane's two consented setup commands
  // (contracts/catalog/claude-code-setup.v1.md), which exist because of Jeff's
  // 2026-09-21 12:49 ruling: that route is the Claude Code sign-in file, so when
  // nobody is signed in the app offers to install the CLI and launch its
  // sign-in, each behind a screen showing exactly what will run. Install carries
  // command/event/reply; sign-in carries a direct command/reply.
  CodexInstall: 'gormlin.codex.install.v1',
  ClaudeCodeInstall: 'gormlin.claude-code.install.v1', ClaudeCodeSignIn: 'gormlin.claude-code.signin.v1',
  PalaceDatabases: 'gormlin.palace.databases.v1', PalaceDatabaseCreate: 'gormlin.palace.database.create.v1', PalaceRecent: 'gormlin.palace.recent.v1', PalaceSet: 'gormlin.palace.set.v1', PalaceGraphQuery: 'gormlin.palace.graph.query.v1', PalaceGraphMutate: 'gormlin.palace.graph.mutate.v1', PalaceSemanticEmbed: 'gormlin.palace.semantic.embed.v1', PalaceSemanticSearch: 'gormlin.palace.semantic.search.v1', PalaceIndexStart: 'gormlin.palace.index.start.v1', PalaceIndexStatus: 'gormlin.palace.index.status.v1', PalaceIndexControl: 'gormlin.palace.index.control.v1',
  // Both recall actions (single and many) travel on this one query schema and
  // are told apart by the request's own action field
  // (contracts/catalog/palace-recall.v1.md, "Wire shape").
  PalaceRecallQuery: 'gormlin.palace.recall.query.v1',
} as const;
export type SchemaValue = (typeof Schema)[keyof typeof Schema];
