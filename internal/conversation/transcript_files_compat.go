package conversation

import "log/slog"

// reusesFlattenedLine accepts one retry difference: the synced line has no
// working_turns and the retry adds them. Builds before interrupted pairs kept
// their journal wrote that flattened line; if their settlement transaction then
// failed, this build retries the same pair. The flattened line is a supported
// shape that loads and replays, so the retry keeps it instead of refusing the
// settlement forever. Any other difference still conflicts.
func reusesFlattenedLine(prior, line transcriptFileLine) bool {
	if prior.Kind != "message" || line.Kind != "message" || prior.Message == nil || line.Message == nil ||
		prior.Message.WorkingTurns != nil || line.Message.WorkingTurns == nil {
		return false
	}
	stripped := *line.Message
	stripped.WorkingTurns = nil
	line.Message = &stripped
	if !sameTranscriptEntry(prior, line) {
		return false
	}
	slog.Default().Warn("conversation.transcript.flattened_line_reused", "module", "conversation",
		"conversation_id", line.ConversationID, "operation_id", line.OperationID, "generation", line.ConversationGeneration,
		"role", line.Role, "entry_id", line.EntryID, "replay_shape", "flattened",
		"reason", "synced_line_without_working_turns_from_earlier_attempt")
	return true
}
