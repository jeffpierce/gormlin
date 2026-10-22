package message

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxComposedInstructionBytes = 196608

// This materialization never changes the ledger-owned Instructions field.
// The returned body lives only in the immutable in-memory dispatch snapshot.
func (a *Authority) resolvePalaceInstructions(ctx context.Context, definition *seam.StandingAgentDefinition) *seam.TypedError {
	definition.ResolvedInstructions = nil
	if definition.Persona == nil && definition.Role == nil {
		return nil
	}
	if a.palaceInstructions == nil {
		return standingAgentError(seam.CodeAgentUnavailable, "palace_instruction_resolver_missing", "The selected Palace persona or role cannot be loaded. No provider turn was started.")
	}
	var parts []string
	for _, source := range []struct {
		label string
		ref   *seam.PalaceInstructionRef
	}{{"Persona", definition.Persona}, {"Role", definition.Role}} {
		if source.ref == nil {
			continue
		}
		snapshot, err := a.palaceInstructions.ResolveInstruction(ctx, *source.ref)
		if err != nil || snapshot.Reference != *source.ref || !utf8.ValidString(snapshot.Content) || len(snapshot.Content) > 65536 {
			a.log.Warn("message: Palace instruction source unavailable", "module", "message", "standing_agent_id", definition.StandingAgentID, "definition_revision", definition.Revision, "layer", source.label, "database", source.ref.Database, "memory_id", source.ref.MemoryID, "digest", source.ref.Digest)
			return standingAgentError(seam.CodeAgentUnavailable, "palace_instruction_source_unavailable", "The selected Palace "+strings.ToLower(source.label)+" revision is unavailable or invalid. Review the saved source in Admin. No provider turn was started.")
		}
		parts = append(parts, source.label+":\n"+snapshot.Content)
	}
	parts = append(parts, "Agent instructions:\n"+definition.Instructions)
	body := strings.Join(parts, "\n\n")
	if len(body) > maxComposedInstructionBytes {
		return standingAgentError(seam.CodeAgentUnavailable, "palace_instruction_composition_limit", "The selected persona, role and agent instructions exceed the combined instruction limit. No provider turn was started.")
	}
	definition.ResolvedInstructions = &body
	return nil
}

func (a *Authority) logPalaceInstructions(job *dispatchJob) {
	definition := job.agentDefinition
	if definition == nil || (definition.Persona == nil && definition.Role == nil) {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	for _, source := range []struct {
		label string
		ref   *seam.PalaceInstructionRef
	}{{"persona", definition.Persona}, {"role", definition.Role}} {
		if source.ref == nil {
			continue
		}
		log.Info("message: Palace instruction revision pinned", "receipt", true, "config_revision", job.op.configRevision, "conversation_id", job.cmd.ConversationID, "standing_agent_id", definition.StandingAgentID, "definition_revision", definition.Revision, "definition_digest", definition.Digest, "layer", source.label, "database", source.ref.Database, "memory_id", source.ref.MemoryID, "source_digest", source.ref.Digest)
	}
}
