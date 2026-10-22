package seam

import "context"

const (
	CodeAgentUnavailable Code = "ERR-AGENT-UNAVAILABLE"
	CodeAgentDisabled    Code = "ERR-AGENT-DISABLED"
)

// StandingAgentDefinition is an immutable operator-authored definition.
// Provider sessions, conversation heads and runtime tool state are not definitions.
type StandingAgentDefinition struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Revision        uint64   `json:"revision"`
	DisplayName     string   `json:"display_name"`
	Enabled         bool     `json:"enabled"`
	Instructions    string   `json:"instructions"`
	// Empty means this identity has no model preference. Nonempty values are
	// retained for historical binding-based definitions and accepted work.
	DefaultModelBindingID OpaqueID              `json:"default_model_binding_id"`
	Digest                string                `json:"digest"`
	Persona               *PalaceInstructionRef `json:"persona,omitempty"`
	Role                  *PalaceInstructionRef `json:"role,omitempty"`
	// ResolvedInstructions is admission-only and never serialized or persisted.
	ResolvedInstructions *string `json:"-"`
	// Source is present only for Palace-elected revisions and gives Admin the
	// exact captured coordinates and both readback digests.
	Source        *StandingAgentElectedSource `json:"source,omitempty"`
	Standing      bool                        `json:"standing"`
	Model         *string                     `json:"model,omitempty"`
	Database      *string                     `json:"database,omitempty"`
	Fallbacks     *[]string                   `json:"fallbacks,omitempty"`
	MaxTokens     *int                        `json:"maxTokens,omitempty"`
	ContextWindow *int                        `json:"contextWindow,omitempty"`
	Temperature   *float64                    `json:"temperature,omitempty"`
	Thinking      *string                     `json:"thinking,omitempty"`
	ThinkingLevel *string                     `json:"thinkingLevel,omitempty"`
	Effort        *string                     `json:"effort,omitempty"`
}

type StandingAgentEdit struct {
	StandingAgentID            OpaqueID `json:"standing_agent_id"`
	ExpectedDefinitionRevision uint64   `json:"expected_definition_revision"`
	DisplayName                string   `json:"display_name"`
	Enabled                    bool     `json:"enabled"`
	Instructions               string   `json:"instructions"`
	// An empty value creates a definition without a default model binding.
	DefaultModelBindingID OpaqueID                  `json:"default_model_binding_id"`
	PalaceSources         *PalaceInstructionSources `json:"palace_sources,omitempty"`
	// Election selects one exact Palace agent_def revision. When set, legacy
	// body fields above are ignored; no body is copied into the ledger.
	Election *StandingAgentElection `json:"election,omitempty"`
}

type StandingAgentElection struct {
	Database          string `json:"database"`
	MemoryID          int64  `json:"memory_id"`
	ExpectedUpdatedAt string `json:"expected_updated_at"`
}

// AcceptedAgentDefinition carries identity evidence, never instruction bodies.
type AcceptedAgentDefinition struct {
	StandingAgentID OpaqueID              `json:"standing_agent_id"`
	Revision        uint64                `json:"revision"`
	Digest          string                `json:"digest"`
	Persona         *PalaceInstructionRef `json:"persona,omitempty"`
	Role            *PalaceInstructionRef `json:"role,omitempty"`
}

// StandingAgentRefusal is a redacted per-identity readback failure. Admin can
// show healthy agents while this one needs repair. Cause is a typed cause name,
// never a Palace body, database error string or transcript fragment.
type StandingAgentRefusal struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Revision        uint64   `json:"revision"`
	Code            Code     `json:"code"`
	Cause           string   `json:"cause"`
}

func (d *StandingAgentDefinition) EffectiveInstructions() string {
	if d == nil {
		return ""
	}
	if d.ResolvedInstructions != nil {
		return *d.ResolvedInstructions
	}
	return d.Instructions
}

// StandingAgentResolver resolves only the exact accepted configuration revision.
// A nil definition denotes an existing unconfigured identity; it adds no defaults.
type StandingAgentResolver interface {
	ResolveStandingAgent(context.Context, ConfigRevision, OpaqueID) (*StandingAgentDefinition, error)
	ResolveStandingAgentBinding(context.Context, ConfigRevision, OpaqueID) (BindingCoordinate, error)
}

type NewAgentConversationCommand struct {
	CatalogActionOwner
	StandingAgentID            OpaqueID `json:"standing_agent_id"`
	ExpectedConfigRevision     uint64   `json:"expected_config_revision"`
	ExpectedDefinitionRevision uint64   `json:"expected_definition_revision"`
	Title                      string   `json:"title,omitempty"`
}

type AgentConversationControl interface {
	NewAgentConversation(context.Context, NewAgentConversationCommand) (ConversationMutation, error)
}

// Palace owns agent_def bodies. The reader below exposes decoded, unelected
// definitions and their generation provenance without leaking a Palace View.
// Store implements that read. ConfigAuthority election and the replacement of
// legacy ledger-authored definitions remain separate work; this wire does not
// migrate existing definitions or elect an agent by itself.

// StandingAgentScope names the catalogued database and profile the reader
// enumerates over -- the same scope standing boot enumeration uses (ruling
// 31: no new configuration field; sourced from the existing palace.profiles
// entry's database, plus the profile name that entry is keyed by).
type StandingAgentScope struct {
	Database string `json:"database"`
	Profile  string `json:"profile"`
}

// StandingAgentBody is Palace-owned agent_def content before election. Pointer
// fields preserve the difference between an absent preference and an explicit
// zero value. No model-binding coordinate is carried in new definitions.
type StandingAgentBody struct {
	Name          *string               `json:"name,omitempty"`
	Enabled       *bool                 `json:"enabled,omitempty"`
	Standing      *bool                 `json:"standing,omitempty"`
	Instructions  *string               `json:"instructions,omitempty"`
	Persona       *PalaceInstructionRef `json:"persona,omitempty"`
	Role          *PalaceInstructionRef `json:"role,omitempty"`
	Model         *string               `json:"model,omitempty"`
	Database      *string               `json:"database,omitempty"`
	Fallbacks     *[]string             `json:"fallbacks,omitempty"`
	MaxTokens     *int                  `json:"maxTokens,omitempty"`
	ContextWindow *int                  `json:"contextWindow,omitempty"`
	Temperature   *float64              `json:"temperature,omitempty"`
	Thinking      *string               `json:"thinking,omitempty"`
	ThinkingLevel *string               `json:"thinkingLevel,omitempty"`
	Effort        *string               `json:"effort,omitempty"`
}

// StandingAgentReadProvenance is the {database, digest, sequence} triple a
// Palace read reports across this seam in place of a View (ruling 8). The
// reader keys freshness on Generation Digest, because it reads memory
// fields (memory_type, the agent_def body), not edge-only state.
type StandingAgentReadProvenance struct {
	Database string `json:"database"`
	Digest   string `json:"digest"`
	Sequence uint64 `json:"sequence"`
}

// StandingAgentDefinitionRead reports one agent in a Palace generation. Exactly
// one of Body and Refusal is set. A malformed or duplicate body is a
// refusal for that agent; it does not prevent other agents from being read.
// The method error on StandingAgentReader is reserved for a failed whole View.
type StandingAgentDefinitionRead struct {
	StandingAgentID OpaqueID                    `json:"standing_agent_id"`
	MemoryID        int64                       `json:"memory_id"`
	Body            *StandingAgentBody          `json:"body,omitempty"`
	Refusal         *TypedError                 `json:"refusal,omitempty"`
	Standing        bool                        `json:"standing"`
	Enabled         bool                        `json:"enabled"`
	Provenance      StandingAgentReadProvenance `json:"provenance"`
}

// StandingAgentReader is the pure selection three other documents reference
// and standing-agent-definitions.v1.md declares once (contradiction 15):
// given an explicitly named catalogued database and the configured agent
// scope, it acquires one View, walks memories in ascending ID, keeps those
// whose memory_type is agent_def, decodes each body under
// standing-agent-definitions.v1.md's strict rules, and returns the typed
// unelected body or per-agent refusal with {database, digest, sequence}
// provenance in internal/seam form.
//
// It writes nothing, bumps no AccessCount or LastAccessed, holds nothing
// past Release, and never elects: election is ConfigAuthority's own command
// (the standing-agent leaf's phase-2b work, ruling 48), not this reader's.
// Its canonical location is beside these wire types; no second reader exists
// and no consumer walks agent_def memories itself.
type StandingAgentReader interface {
	ReadStandingAgents(context.Context, StandingAgentScope) ([]StandingAgentDefinitionRead, error)
}

// StandingAgentCapture selects one exact agent_def memory revision. The body is
// transient preparation data; only Reference and BodyDigest may enter an
// election row. Palace keeps the immutable bytes behind Reference.
type StandingAgentCapture struct {
	StandingAgentID   OpaqueID `json:"standing_agent_id"`
	Database          string   `json:"database"`
	MemoryID          int64    `json:"memory_id"`
	ExpectedUpdatedAt string   `json:"expected_updated_at"`
}

type StandingAgentCapturedDefinition struct {
	Reference  PalaceInstructionRef `json:"reference"`
	BodyDigest string               `json:"body_digest"`
	Body       StandingAgentBody    `json:"-"`
}

type StandingAgentCaptureStore interface {
	CaptureStandingAgent(context.Context, StandingAgentCapture) (StandingAgentCapturedDefinition, error)
}

// StandingAgentElectedSource is the ledger's opaque reference to one elected
// Palace revision. It contains no definition body or instruction text.
type StandingAgentElectedSource struct {
	StandingAgentID  OpaqueID             `json:"standing_agent_id"`
	Revision         uint64               `json:"revision"`
	ConfigRevision   uint64               `json:"config_revision"`
	Reference        PalaceInstructionRef `json:"reference"`
	BodyDigest       string               `json:"body_digest"`
	DefinitionDigest string               `json:"definition_digest"`
}

// StandingAgentCapturedResolver verifies exactly the elected snapshot. It
// never reads the source memory's current content as a fallback.
type StandingAgentCapturedResolver interface {
	ResolveStandingAgentCapture(context.Context, StandingAgentElectedSource) (StandingAgentBody, error)
}
