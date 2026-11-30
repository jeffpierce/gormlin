package message

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// compactionContinuationSink carries the continuation turn's terminal records.
// No page request stands behind this turn, so the durable frames are how the
// chat learns about it; the log is how the host's own diagnostics see it.
type compactionContinuationSink struct{ authority *Authority }

func (*compactionContinuationSink) Accepted(seam.Accepted) error { return nil }
func (*compactionContinuationSink) Emit(seam.StreamEvent) error  { return nil }

func (s *compactionContinuationSink) Result(ev seam.Result) error {
	s.authority.log.Info("message: controlled compaction continuation turn finished", "module", "message", "receipt", true,
		"decision_point", "controlled_compaction_continuation", "operation_id", ev.OperationID,
		"conversation_id", ev.ConversationID, "outcome", string(ev.Outcome))
	return nil
}

func (s *compactionContinuationSink) Error(ev seam.ErrorEvent) error {
	s.authority.log.Warn("message: controlled compaction continuation turn failed", "module", "message", "receipt", true,
		"decision_point", "controlled_compaction_continuation", "operation_id", ev.OperationID, "message_id", ev.MessageID,
		"cause", typedCauseType(ev.Error), "cause_message", ev.Error.Message,
		"effect", "the chat stays idle until the operator types")
	return nil
}
