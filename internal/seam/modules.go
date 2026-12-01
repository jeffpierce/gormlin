package seam

import "slices"

// ModuleName is a registered debug module name.
//
// The operator contract these names serve:
// `gormlin --debug=browser,bridge` takes a comma-separated list of REGISTERED
// names, `--debug=all` is an explicit opt-in, `--debug-list` discovers the
// valid names, an unknown name is REJECTED, and a bare `--debug` prints usage
// instead of turning everything on. Registry below is the list --debug-list
// prints and LookupModule is the rejection gate; neither invents a name.
type ModuleName string

const (
	ModuleCLI               ModuleName = "cli"
	ModuleConfig            ModuleName = "config"
	ModuleDiag              ModuleName = "diag"
	ModuleConversation      ModuleName = "conversation"
	ModuleCredential        ModuleName = "credential"
	ModuleProviderAnthropic ModuleName = "provider.anthropic"
	ModuleProviderCodex     ModuleName = "provider.codex"
	ModuleProviderGemini    ModuleName = "provider.gemini"
	ModuleProviderOllama    ModuleName = "provider.ollama"
	ModuleModelDiscovery    ModuleName = "modeldiscovery"
	ModuleMessage           ModuleName = "message"
	ModuleUsage             ModuleName = "usage"
	ModuleGoals             ModuleName = "goals"
	ModulePricing           ModuleName = "pricing"
	ModuleBilling           ModuleName = "billing"
	ModuleJobs              ModuleName = "jobs"
	ModuleBridge            ModuleName = "bridge"
	// ModulePoll carries the per-request lines of routine reads the page repeats on a timer
	// (bridge receive/enqueue/job lines and the CEF dispatch of their reply). Those lines are
	// Debug (a slow or failed one is Info or Warn with its cause), so an idle window is quiet
	// at the default WARN level and at INFO; --debug=poll adds them at any level.
	ModulePoll   ModuleName = "poll"
	ModuleShell  ModuleName = "shell"
	ModuleAssets ModuleName = "assets"
	// Tool families: "tools" is the shared surface (policy
	// decisions, artifact store, workspace-root receipt); the two family
	// modules carry per-action diagnostics.
	ModuleTools          ModuleName = "tools"
	ModuleToolsExec      ModuleName = "tools.exec"
	ModuleToolsFS        ModuleName = "tools.fs"
	ModuleToolsWebSearch ModuleName = "tools.web_search"
	ModuleWebFetch       ModuleName = "web_fetch"
	ModuleMCPClient      ModuleName = "mcp.client"
	ModuleMS365MCP       ModuleName = "mcp.ms365"
	// The embedded CEF browser host, DOM bridge, and browser tool
	// family all log under this one module.
	ModuleBrowser ModuleName = "browser"
	// ModuleBrowserWebMCP is WebMCP: the page polyfill's native channel, the
	// host registry, consent, calls, audit and the discovery index. Selecting
	// "browser" enables it too; selecting it alone traces only WebMCP.
	ModuleBrowserWebMCP  ModuleName = "browser.webmcp"
	ModuleComputer       ModuleName = "computer"
	ModuleSingleInstance ModuleName = "singleinstance"
	// ModuleTeams is Teams channels, wakes and reply posting; ModuleDiscord is
	// the operator DM gateway. Both tagged records before they could be selected.
	ModuleTeams   ModuleName = "teams"
	ModuleDiscord ModuleName = "discord"
	// ModuleAgents is standing agents: definitions, route initialization,
	// presence assignment and lifecycle receipts.
	ModuleAgents ModuleName = "agents"
	// Capability owners whose records were already tagged with these names but
	// could not be selected: an unregistered name is rejected by --debug and its
	// Info records were reachable only through --debug=all. A selected module
	// also enables its dotted descendants (browser -> browser.dom,
	// provider.codex -> provider.codex.managed); see diag.Handler.
	ModulePalace ModuleName = "palace"
	// Palace projection families, registered so each one can be selected on
	// its own (plus palace.index_coverage, for the index-coverage projection:
	// a module a contract names and the registry does not contain is a defect
	// in one of the two). They are dotted
	// descendants of "palace": selecting "palace" enables all of them, and
	// selecting one traces just that family without a source edit.
	ModulePalaceRecall        ModuleName = "palace.recall"
	ModulePalaceSimilarity    ModuleName = "palace.similarity"
	ModulePalaceCitations     ModuleName = "palace.citations"
	ModulePalaceCrosslink     ModuleName = "palace.crosslink"
	ModulePalaceBackup        ModuleName = "palace.backup"
	ModulePalaceToolFace      ModuleName = "palace.toolface"
	ModulePalaceIndexCoverage ModuleName = "palace.index_coverage"
	ModuleReview              ModuleName = "review"
	ModuleDAG                 ModuleName = "dag"
	ModuleAlerts              ModuleName = "alerts"
	ModuleHeartbeat           ModuleName = "heartbeat"
	// ModuleRouting is route pools and Auto (internal/routing, internal/systemone):
	// each decision-model request and its probabilities, Auto's members and
	// prices, the decision model's status and download, rejections and fallback.
	ModuleRouting        ModuleName = "routing"
	ModuleProviderHost   ModuleName = "providerhost"
	ModuleProviderOpenAI ModuleName = "provider.openai"
	ModuleImageImport    ModuleName = "imageimport"
	// ModuleProcess is child-process creation (internal/procspawn): on macOS
	// every spawn, spawn failure and exit, by executable base name only.
	ModuleProcess ModuleName = "process"
	// ModuleClaudeCode is the Claude Code setup host: the consented install of
	// the CLI and the launch of its sign-in. Both write receipts under this
	// name, so it is registered here — a contract naming a module the registry
	// does not contain is a defect in one of the two.
	ModuleClaudeCode ModuleName = "claudecode"
	ModuleUI         ModuleName = "ui"
	ModuleUIEvents   ModuleName = "ui.events"
	// ModuleSecureJar is the secure browser profile cookie jar: counts and
	// durations only, never cookie names, values or domains.
	ModuleSecureJar ModuleName = "securejar"
	// ModuleSSO is the identity authority (internal/sso): discovery, sign-in,
	// ID token validation, refresh, sign-out and each secure-browsing reach
	// decision.
	ModuleSSO ModuleName = "sso"
	// ModuleArtifacts is the Artifacts surface (internal/artifactsvc): list,
	// read, previews, their cache and engine outages, and open/reveal receipts.
	// ModuleArtifactPreview is the preview engines under it (PDF, spreadsheet,
	// Office); rtifactpreview.office is its dotted descendant.
	ModuleArtifacts       ModuleName = "artifacts"
	ModuleArtifactPreview ModuleName = "artifactpreview"
)

// registry is the implemented module set, in --debug-list display order.
var registry = []ModuleName{
	ModuleCLI,
	ModuleConfig,
	ModuleDiag,
	ModuleConversation,
	ModuleCredential,
	ModuleProviderAnthropic,
	ModuleProviderCodex,
	ModuleProviderGemini,
	ModuleProviderOllama,
	ModuleModelDiscovery,
	ModuleMessage,
	ModuleUsage,
	ModuleGoals,
	ModulePricing,
	ModuleBilling,
	ModuleJobs,
	ModuleBridge,
	ModulePoll,
	ModuleShell,
	ModuleAssets,
	ModuleTools,
	ModuleToolsExec,
	ModuleToolsFS,
	ModuleToolsWebSearch,
	ModuleWebFetch,
	ModuleMCPClient,
	ModuleMS365MCP,
	ModuleBrowser,
	ModuleBrowserWebMCP,
	ModuleComputer,
	ModuleSingleInstance,
	ModuleTeams,
	ModuleDiscord,
	ModuleAgents,
	ModulePalace,
	ModulePalaceRecall,
	ModulePalaceSimilarity,
	ModulePalaceCitations,
	ModulePalaceCrosslink,
	ModulePalaceBackup,
	ModulePalaceToolFace,
	ModulePalaceIndexCoverage,
	ModuleReview,
	ModuleDAG,
	ModuleAlerts,
	ModuleHeartbeat,
	ModuleRouting,
	ModuleProviderHost,
	ModuleProviderOpenAI,
	ModuleImageImport,
	ModuleProcess,
	ModuleClaudeCode,
	ModuleUI,
	ModuleUIEvents,
	ModuleSecureJar,
	ModuleSSO,
	ModuleArtifacts,
	ModuleArtifactPreview,
}

// Registry returns the registered debug module names. The copy is deliberate:
// a caller cannot mutate the registry by holding the slice.
func Registry() []ModuleName { return slices.Clone(registry) }

// LookupModule resolves a name supplied on the command line or through a live
// config edit. It reports false for an unregistered name, which the caller
// must reject rather than ignore.
func LookupModule(name string) (ModuleName, bool) {
	m := ModuleName(name)
	if slices.Contains(registry, m) {
		return m, true
	}
	return "", false
}

// Logging convention for every leaf, using log/slog:
//
//	log.With(seam.LogKeyModule, string(seam.ModuleMessage),
//	         seam.LogKeyOperationID, string(env.OperationID),
//	         seam.LogKeyTraceID, string(env.TraceID))
//
// Every record a leaf emits carries these three attributes so a filtering
// Handler can select by module and an operator can correlate by operation.
// internal/diag builds that Handler; leaves do not filter their own output.
//
// Warnings, errors, and required durable operation receipts stay available
// without any --debug selection. Expensive debug payloads are
// built lazily, only when the module is enabled.
const (
	LogKeyModule      = "module"
	LogKeyOperationID = "op_id"
	LogKeyTraceID     = "trace_id"
)
