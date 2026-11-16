package seam

import "context"

const (
	CodeAgentUnavailable Code = "ERR-AGENT-UNAVAILABLE"
	CodeAgentDisabled    Code = "ERR-AGENT-DISABLED"
)

// StandingAgentDefinition is a standing agent as Palace defines it: its
// agent_def entry plus the soul, role and agent_instructions entries that
// agent_def names in the agents database (project lead, 2026-10-27: "It takes a soul
// entry, a role entry, and agent_instructions entry, no hashes, no nothing").
// Instructions is those three entries' text, read at turn time and joined.
type StandingAgentDefinition struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	// Revision is the agent_def entry number. Nothing is computed from it.
	Revision     uint64 `json:"revision"`
	DisplayName  string `json:"display_name"`
	Enabled      bool   `json:"enabled"`
	Instructions string `json:"-"`
	// PersonName is what the person asked to be called, filled from configuration
	// when the definition is resolved for a turn; empty when they gave no name.
	PersonName string `json:"-"`
	// AboutDatabase is the database the setup profile routes the about role to
	// (SetupAboutDatabase), filled the same way; empty when no setup routed it.
	AboutDatabase string `json:"-"`
	// Entry numbers in the Palace agents database (a tooltip shows them).
	AgentDefEntry     int64 `json:"agent_def_entry"`
	SoulEntry         int64 `json:"soul_entry,omitempty"`
	RoleEntry         int64 `json:"role_entry,omitempty"`
	InstructionsEntry int64 `json:"agent_instructions_entry,omitempty"`
	// Empty means this identity has no model preference. Nonempty values are
	// retained for historical binding-based definitions and accepted work.
	DefaultModelBindingID OpaqueID  `json:"default_model_binding_id"`
	Standing              bool      `json:"standing"`
	Model                 *string   `json:"model,omitempty"`
	Database              *string   `json:"database,omitempty"`
	Fallbacks             *[]string `json:"fallbacks,omitempty"`
	MaxTokens             *int      `json:"maxTokens,omitempty"`
	ContextWindow         *int      `json:"contextWindow,omitempty"`
	Temperature           *float64  `json:"temperature,omitempty"`
	Thinking              *string   `json:"thinking,omitempty"`
	ThinkingLevel         *string   `json:"thinkingLevel,omitempty"`
	Effort                *string   `json:"effort,omitempty"`
	// Tools is the role entry's tool list (internal/standingagent
	// ParseRoleTools). nil means the role has no list and grants every tool.
	Tools *[]string `json:"tools,omitempty"`
}

// AcceptedAgentDefinition carries identity evidence, never instruction bodies:
// the agent_def entry and the three entry numbers it named for this work.
type AcceptedAgentDefinition struct {
	StandingAgentID   OpaqueID `json:"standing_agent_id"`
	Revision          uint64   `json:"revision"`
	SoulEntry         int64    `json:"soul_entry,omitempty"`
	RoleEntry         int64    `json:"role_entry,omitempty"`
	InstructionsEntry int64    `json:"agent_instructions_entry,omitempty"`
}

// StandingAgentRefusal is a redacted per-identity readback failure. Admin can
// show healthy agents while this one needs repair. Cause is a typed cause name,
// never a Palace body, database error string or transcript fragment.
type StandingAgentRefusal struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Revision        uint64   `json:"revision"`
	Code            Code     `json:"code"`
	Cause           string   `json:"cause"`
	// AgentDefEntry is the one agent_def entry this agent has, the entry Admin's
	// Delete removes. It is absent when several agent_def entries conflict.
	AgentDefEntry int64 `json:"agent_def_entry,omitempty"`
}

// EffectiveInstructions is the standing-agent text every provider request
// carries: the soul, role and agent_instructions entries, then a Person section
// when the person gave a name or setup routed the about role. It names who the
// agent works with and says notes about them go to the about role's database.
// The bootstrap lists that database but nothing else says what the role holds.
// With neither, the entries' text is sent unchanged.
func (d *StandingAgentDefinition) EffectiveInstructions() string {
	if d == nil {
		return ""
	}
	if d.PersonName == "" && d.AboutDatabase == "" {
		return d.Instructions
	}
	person, them := "Person:\n", "the person you work with"
	if d.PersonName != "" {
		person, them = person+"The person you work with asks to be called "+d.PersonName+".", "them"
	}
	if d.AboutDatabase != "" {
		if d.PersonName != "" {
			person += " "
		}
		person += "Keep notes about " + them + " in the Palace database for the about role."
	}
	if d.Instructions == "" {
		return person
	}
	return d.Instructions + "\n\n" + person
}

// StandingAgentResolver reads a standing agent from Palace. A nil definition
// means the identity exists but has no agent_def yet.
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

// StandingAgentBody is the content of an agent_def entry. soul, role and
// agent_instructions are entry numbers in the agents database. Pointer fields
// preserve the difference between an absent preference and an explicit zero.
type StandingAgentBody struct {
	Name              *string   `json:"name,omitempty"`
	Enabled           *bool     `json:"enabled,omitempty"`
	Standing          *bool     `json:"standing,omitempty"`
	Soul              *int64    `json:"soul,omitempty"`
	Role              *int64    `json:"role,omitempty"`
	AgentInstructions *int64    `json:"agent_instructions,omitempty"`
	Model             *string   `json:"model,omitempty"`
	Database          *string   `json:"database,omitempty"`
	Fallbacks         *[]string `json:"fallbacks,omitempty"`
	MaxTokens         *int      `json:"maxTokens,omitempty"`
	ContextWindow     *int      `json:"contextWindow,omitempty"`
	Temperature       *float64  `json:"temperature,omitempty"`
	Thinking          *string   `json:"thinking,omitempty"`
	ThinkingLevel     *string   `json:"thinkingLevel,omitempty"`
	Effort            *string   `json:"effort,omitempty"`
}

// StandingAgentEntries reads standing agents from the Palace agents database:
// each agent_def entry and the soul, role and agent_instructions entries it
// names, as they are right now. Nothing is hashed, captured or elected.
type StandingAgentEntries interface {
	ReadStandingAgent(ctx context.Context, id OpaqueID) (*StandingAgentDefinition, error)
	ListStandingAgents(ctx context.Context) ([]StandingAgentDefinition, []StandingAgentRefusal, error)
}
