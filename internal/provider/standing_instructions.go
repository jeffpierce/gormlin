package provider

import (
	_ "embed"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlinOperatingPrompt is the built-in operating prompt every provider request
// carries ahead of the standing-agent block. Its bytes come from this
// repository (gormlin.md), never from a skill, an operator file or a Palace
// entry.
//
//go:embed gormlin.md
var gormlinOperatingPrompt string

// gormlinOperatingPromptSeparator keeps the built-in operating prompt
// structurally distinct from the replacement policy that follows it. It is
// used for both an empty and a nonempty definition, so a revocation still
// arrives with the operating prompt intact.
const gormlinOperatingPromptSeparator = "\n\n---\n\n"

const standingAgentInstructionHeader = "Gormlin standing-agent replacement policy:\nEarlier instructions supplied by a Gormlin standing-agent definition, including its formatting and task rules, are superseded. Apply only the current standing-agent block below. User requests and unrelated system/developer instructions remain in effect. Do not copy superseded standing-agent prefixes, formatting, or task rules merely because earlier assistant replies used them.\n\n"

// StandingAgentInstructionWrapperFormat is the diagnostic identity of this
// provider-side replacement framing. It is metadata only; instruction bodies
// are never placed in diagnostics.
const StandingAgentInstructionWrapperFormat = "replacement-v2"

// hostContextMeasurementNote keeps the context reading a measurement rather
// than a cue to stop, hold or close out before automatic compaction.
const hostContextMeasurementNote = "Host context note: the ctx reading in the host's [hs ...] line is a measurement, not a reason to stop, hold or wrap up. Keep working on the authorized task across automatic compaction. At natural task boundaries, save completed work, the next action and the ids of work in flight (goal progress, Palace, commits, job ids), then keep going."

// ComposeStandingAgentInstructions prepends the built-in operating prompt to
// the replacement framing, then makes the current definition authoritative
// without changing its source bytes. An empty, present definition is an
// explicit revocation rather than permission to retain an earlier block.
func ComposeStandingAgentInstructions(instructions string) string {
	preamble := strings.TrimRight(gormlinOperatingPrompt, "\n")
	return preamble + gormlinOperatingPromptSeparator + composeStandingAgentInstructions(instructions)
}

// RequestStandingInstructions is the one rule for whether a provider request
// carries the built-in operating prompt and standing-agent block, shared by the
// provider adapters and every host estimate of the request they send.
//
// A present definition always composes, so a purpose-scoped request that was
// handed one keeps it. Without a definition only an ordinary model turn on a
// bound route composes, with the same explicit "block: none" revocation a
// present-but-empty definition gets. MCP sampling, context summaries and
// estimates of a bare message carry nothing: they have a purpose or no route.
func RequestStandingInstructions(req seam.DispatchRequest) string {
	if req.AgentDefinition != nil {
		return ComposeStandingAgentInstructions(req.AgentDefinition.EffectiveInstructions())
	}
	if req.Purpose != "" || !req.Binding.ExecutionMode.Valid() {
		return ""
	}
	return ComposeStandingAgentInstructions("")
}

func composeStandingAgentInstructions(instructions string) string {
	if instructions == "" {
		return standingAgentInstructionHeader + "Current standing-agent block: none. No standing-agent instructions apply.\n\n" + hostContextMeasurementNote
	}
	return standingAgentInstructionHeader + "Current standing-agent block begins.\n" + instructions + "\nCurrent standing-agent block ends.\n\n" + hostContextMeasurementNote
}
