package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveChildStop(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readChildStop(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("child_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}

func resolveOperatorWorkStop(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readWorkOperatorStop(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("worker_roster_operator_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}

// operatorStopOwnsResult reports whether an operator stop is a child result of
// its own. A stop of a running invocation cancels that operation, and the
// operation's own terminal result (cancelled, or completed when it finished
// before the cancel took hold) is the one result of the cancel; capturing the
// stop too gave one cancelled child two results and two parent wakes. The stop
// stands alone when the stopped invocation had already completed before the
// stop, as a rollover handoff, when a forceful steer had ended its turn before
// the stop, or when its operation is not in the journal.
// Before means journal order: the result frame's conversation sequence is at
// or below the mark taken when the stop was recorded, never frame times.
func operatorStopOwnsResult(entry workStopEntry) bool {
	stop := entry.receipt
	op := stop.LatestOperationID
	if _, accepted := operationFrame(op, "accepted"); !accepted {
		slog.Debug("operator stop is its own child result: stopped operation not in the journal", "module", "conversation",
			"work_origin_id", stop.WorkOriginID, "stop_id", stop.StopID, "operation_id", op)
		return true
	}
	frame, finished := operationFrame(op, "result")
	if !finished {
		slog.Debug("operator stop withheld as a child result: the stopped operation's own result is still to come", "module", "conversation",
			"work_origin_id", stop.WorkOriginID, "stop_id", stop.StopID, "operation_id", op)
		return false
	}
	var result struct {
		Outcome seam.Outcome     `json:"outcome"`
		Error   *seam.TypedError `json:"error"`
	}
	before := frame.ConversationSequence <= entry.journalMark
	owns := json.Unmarshal(frame.Payload, &result) != nil || ((result.Outcome == seam.OutcomeCompleted || seam.CutBySteer(result.Outcome, result.Error)) && before)
	slog.Debug("operator stop child result decision", "module", "conversation", "work_origin_id", stop.WorkOriginID, "stop_id", stop.StopID,
		"operation_id", op, "operation_outcome", result.Outcome, "result_sequence", frame.ConversationSequence,
		"stop_journal_mark", entry.journalMark, "result_before_stop", before, "stop_is_result", owns)
	return owns
}

// stopJournalMark is the newest journal sequence of the stopped operation's
// conversation at the moment the stop is recorded (0 when the operation has no
// accepted frame; operatorStopOwnsResult does not compare then).
func stopJournalMark(op seam.OpaqueID) int64 {
	accepted, ok := journalFrameFor(op, "accepted")
	if !ok {
		return 0
	}
	return journalLatestSequence(string(accepted.ConversationID))
}
