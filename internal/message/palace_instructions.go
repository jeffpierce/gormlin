package message

import "unicode/utf8"

// logPalaceInstructions is the per-turn receipt of which Palace entries made
// this agent (its soul, role and instruction entry numbers) and whether the
// person's name went with them. The text and the name never enter diagnostics.
func (a *Authority) logPalaceInstructions(job *dispatchJob) {
	definition := job.agentDefinition
	if definition == nil {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	log.Info("standing agent entries read", "receipt", true, "conversation_id", job.cmd.ConversationID,
		"standing_agent_id", definition.StandingAgentID, "agent_def_entry", definition.AgentDefEntry,
		"soul_entry", definition.SoulEntry, "role_entry", definition.RoleEntry,
		"agent_instructions_entry", definition.InstructionsEntry, "instruction_bytes", len(definition.Instructions),
		"person_name_set", definition.PersonName != "", "person_name_chars", utf8.RuneCountInString(definition.PersonName))
}
