package seam

import "context"

// Credential discovery is the additive machine-fact read defined by
// contracts/catalog/credential-discovery.v1.md. It reports presence only: no
// credential value, length, prefix, or fingerprint may reach a row, a log, a
// receipt, or a diagnostic. It enrolls nothing and changes no selection.
const CredentialDiscoverySchema = "gormlin.credential-discovery.v1"

type CredentialSourceProvider string

const (
	CredentialSourceProviderAnthropic CredentialSourceProvider = "anthropic"
	CredentialSourceProviderOpenAI    CredentialSourceProvider = "openai"
	CredentialSourceProviderGemini    CredentialSourceProvider = "gemini"
	CredentialSourceProviderOllama    CredentialSourceProvider = "ollama"
	CredentialSourceProviderCodex     CredentialSourceProvider = "codex"
)

type CredentialSourceKind string

const (
	CredentialSourceKindEnv              CredentialSourceKind = "env"
	CredentialSourceKindClaudeSignInFile CredentialSourceKind = "claude-signin-file"
	CredentialSourceKindOllamaLocal      CredentialSourceKind = "ollama-local"
	CredentialSourceKindOllamaSignedIn   CredentialSourceKind = "ollama-signed-in"
	// CredentialSourceKindCodexExecutable reports the Codex executable this
	// machine has. Endpoint is one resolved absolute path and Provenance says
	// where it came from; a completed search that resolved nothing is absent.
	CredentialSourceKindCodexExecutable CredentialSourceKind = "codex-executable"
	// The three prerequisite-executable kinds of the 2026-09-22 additive rows in
	// contracts/catalog/credential-discovery.v1.md. They exist for the Claude
	// subscription route: signing in to Claude Code needs the CLI, installing the
	// CLI needs npm, and npm needs Node. Each is presence only, with Endpoint set
	// to the one resolved absolute path this host would launch and Provenance
	// saying where the search found it — a path is a machine fact the app shows,
	// never one it asks for.
	//
	// An executable row is a MACHINE FACT and never a credential: found means
	// "this program is on this machine", not "a credential exists". Nothing may
	// enroll one, and gormlin.source-models.v1 refuses one as unsupported.
	CredentialSourceKindNodeExecutable   CredentialSourceKind = "node-executable"
	CredentialSourceKindNpmExecutable    CredentialSourceKind = "npm-executable"
	CredentialSourceKindClaudeExecutable CredentialSourceKind = "claude-executable"
)

// CredentialSourceState is what this read observed. The host never publishes
// CredentialSourceFound for a candidate it did not observe, and every
// unreachable or not-checked row carries a CredentialDiscoveryCause.
type CredentialSourceState string

const (
	CredentialSourceFound       CredentialSourceState = "found"
	CredentialSourceAbsent      CredentialSourceState = "absent"
	CredentialSourceUnreachable CredentialSourceState = "unreachable"
	CredentialSourceNotChecked  CredentialSourceState = "not-checked"
)

// CredentialDiscoveryCause is the closed cause vocabulary for a row that is not
// found or absent. PathSearchNotAuthorized is no longer the standing Codex
// answer: the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md ("Known-location search and
// operator override") authorizes the per-OS location search, PATH included. The
// value stays registered for a candidate a host genuinely may not search.
type CredentialDiscoveryCause string

const (
	CredentialCauseEndpointUnreachable     CredentialDiscoveryCause = "endpoint-unreachable"
	CredentialCauseObservationUnavailable  CredentialDiscoveryCause = "observation-unavailable"
	CredentialCausePathSearchNotAuthorized CredentialDiscoveryCause = "path-search-not-authorized"
)

// CredentialSourceProvenance says where a row's resolved absolute executable
// path came from. It is present only on a row whose Endpoint is such a path.
// ProvenanceUserPicked is a path the host itself resolved from the native OS GUI
// file picker it opened; the page never supplies, names, or echoes a path, so no
// value here can originate in a page.
type CredentialSourceProvenance string

const (
	ProvenanceKnownLocation   CredentialSourceProvenance = "known-location"
	ProvenanceConfiguredRoute CredentialSourceProvenance = "configured-route"
	ProvenanceUserPicked      CredentialSourceProvenance = "user-picked"
)

// CredentialDiscoveryRequest carries no page input. The page never names an
// environment variable, file path, or endpoint; the host owns the candidate
// table. The principal is stamped by the bridge, never by the page.
type CredentialDiscoveryRequest struct {
	PrincipalID OpaqueID `json:"-"`
}

// DiscoveredCredentialSource is one candidate row. SourceID is stable across
// reads for the same candidate and is the only handle a later command may name.
// Label is consumer-facing (for example "ANTHROPIC_API_KEY").
type DiscoveredCredentialSource struct {
	SourceID string                   `json:"source_id"`
	Provider CredentialSourceProvider `json:"provider"`
	Kind     CredentialSourceKind     `json:"kind"`
	Label    string                   `json:"label"`
	State    CredentialSourceState    `json:"state"`
	EnvName  string                   `json:"env_name,omitempty"`
	Endpoint string                   `json:"endpoint,omitempty"`
	// InstallationPath is the host-observed locator whose current executable
	// Endpoint resolved to. Enrollment can retain it while showing Endpoint.
	InstallationPath string                   `json:"installation_path,omitempty"`
	CauseType        CredentialDiscoveryCause `json:"cause_type,omitempty"`
	// Provenance accompanies an Endpoint that is a resolved absolute executable
	// path, and is empty otherwise.
	Provenance CredentialSourceProvenance `json:"provenance,omitempty"`
}

// CredentialDiscoverySnapshot is a fresh bounded observation with no durable
// state, receipt, or revision. Rows expire with ObservedAt; a stale row is not
// authority for anything.
type CredentialDiscoverySnapshot struct {
	SchemaVersion string                       `json:"schema_version"`
	ObservedAt    string                       `json:"observed_at"`
	Sources       []DiscoveredCredentialSource `json:"sources"`
}

// CredentialDiscoveryEnvNames is the fixed well-known candidate table. It is
// the only set of variables discovery may look for, and it holds names only.
var CredentialDiscoveryEnvNames = map[CredentialSourceProvider][]string{
	CredentialSourceProviderAnthropic: {"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
	CredentialSourceProviderOpenAI:    {"OPENAI_API_KEY"},
	CredentialSourceProviderGemini:    {"GEMINI_API_KEY", "GOOGLE_API_KEY"},
	CredentialSourceProviderOllama:    {"OLLAMA_API_KEY"},
}

// CredentialDiscoveryOllamaEndpoint is the only local daemon address discovery
// probes. It is never accepted from a page.
const CredentialDiscoveryOllamaEndpoint = "http://127.0.0.1:11434"

const CredentialDiscoverySourceLimit = 64

// CredentialDiscovery is the host read. A failed probe degrades that one row's
// state and cause; only a whole-read failure returns an error.
type CredentialDiscovery interface {
	Discover(context.Context, CredentialDiscoveryRequest) (CredentialDiscoverySnapshot, error)
}
