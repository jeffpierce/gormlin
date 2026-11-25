package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ContextAttemptReader reads one retained request's attribution by id (the
// usage store, usage.Store.ContextAttempt). The meter and preparation hold
// only a measurement's attempt id; this gives them its sequence.
type ContextAttemptReader interface {
	ContextAttempt(id seam.OpaqueID) (seam.UsageAttribution, bool)
}

// handoffCheckpointTrigger is the trigger conversation/context_handoff_inplace.go
// writes on the checkpoint a controlled in-place compaction saves.
const handoffCheckpointTrigger = "controlled_handoff"

// CheckpointOrder is how ObservationPredatesCheckpoint decided, with the
// sequences it compared, for the caller's log line.
type CheckpointOrder struct {
	Predates          bool
	Basis             string
	AttemptGeneration int
	CoveredGeneration int
	AttemptOrdinal    int
	SummaryOrdinal    int
	SameOperation     bool
}

// ObservationPredatesCheckpoint decides by sequence whether m's provider count
// came from a request the checkpoint replaced (its prompt is the old, larger
// context). A request on a head older than the one the checkpoint covers
// predates it; one on a newer head follows it. On the covered head itself:
//   - a controlled handoff covers the head its compaction turn committed, so
//     any request on that head came after the handoff;
//   - a checkpoint written while preparing a request covers the head that
//     request runs on: the writing operation's requests after its summary
//     requests (higher dispatch ordinal) follow it, earlier ones predate it,
//     and another operation's request on that head predates it.
//
// The clock decides only when the request has no recorded sequence (a usage
// line written before ordinals were saved, or no attempt reader): Basis says so.
func ObservationPredatesCheckpoint(attempts any, m seam.ContextWindowMeasurement, cp *seam.ContextCheckpoint) CheckpointOrder {
	if cp == nil {
		return CheckpointOrder{Basis: "no_checkpoint"}
	}
	o := CheckpointOrder{CoveredGeneration: cp.CoveredGeneration}
	if m.MeasurementSource == seam.ContextMeasurementLocalEstimate {
		// Counted from the prepared (already compacted) request itself.
		o.Basis = "local_estimate"
		return o
	}
	reader, _ := attempts.(ContextAttemptReader)
	var a seam.UsageAttribution
	found := false
	if reader != nil && m.AttemptID != "" {
		a, found = reader.ContextAttempt(m.AttemptID)
	}
	if !found || a.DispatchOrdinal <= 0 {
		o.Basis = "observed_at_no_sequence"
		o.Predates = m.ObservedAt != nil && !m.ObservedAt.After(cp.CreatedAt)
		return o
	}
	o.AttemptGeneration, o.AttemptOrdinal = a.Generation, a.DispatchOrdinal
	o.SameOperation = a.OperationID == cp.CreatedByOperationID
	switch {
	case a.Generation < cp.CoveredGeneration:
		o.Predates, o.Basis = true, "conversation_generation"
	case a.Generation > cp.CoveredGeneration:
		o.Basis = "conversation_generation"
	case cp.Trigger == handoffCheckpointTrigger:
		o.Basis = "handoff_covers_committed_head"
	case !o.SameOperation:
		o.Predates, o.Basis = true, "covered_head_other_operation"
	default:
		o.SummaryOrdinal = summaryOrdinal(reader, cp)
		if o.SummaryOrdinal > 0 {
			o.Predates, o.Basis = a.DispatchOrdinal < o.SummaryOrdinal, "dispatch_ordinal"
		} else {
			// No summary request of this operation is retained to compare with;
			// treat the count as the old context so it never triggers a repeat.
			o.Predates, o.Basis = true, "summary_ordinal_unavailable"
		}
	}
	return o
}

// summaryOrdinal is the highest dispatch ordinal among the requests that
// wrote the checkpoint's summary, 0 when none is retained with one.
func summaryOrdinal(reader ContextAttemptReader, cp *seam.ContextCheckpoint) int {
	highest := 0
	for _, id := range cp.SummaryUsageAttemptIDs {
		if a, ok := reader.ContextAttempt(id); ok && a.OperationID == cp.CreatedByOperationID && a.DispatchOrdinal > highest {
			highest = a.DispatchOrdinal
		}
	}
	return highest
}

// checkpointOrder is ObservationPredatesCheckpoint against this host's usage
// store, logged for the preparation step that asked.
func (a *Authority) checkpointOrder(job *dispatchJob, m seam.ContextWindowMeasurement, cp *seam.ContextCheckpoint, caller string) CheckpointOrder {
	o := ObservationPredatesCheckpoint(a.usageStore, m, cp)
	LogCheckpointOrder(a.log, "message", caller, job.cmd.ConversationID, m, cp, o)
	return o
}

// LogCheckpointOrder writes the ordering decision at DEBUG: which request's
// count was compared with which saved summary, the sequences, and the result.
func LogCheckpointOrder(log *slog.Logger, module, caller string, conversationID seam.OpaqueID,
	m seam.ContextWindowMeasurement, cp *seam.ContextCheckpoint, o CheckpointOrder) {
	if log == nil || cp == nil {
		return
	}
	log.Debug("context count ordered against saved summary", "module", module, "caller", caller,
		"conversation_id", conversationID, "checkpoint_id", cp.ID, "checkpoint_trigger", cp.Trigger,
		"checkpoint_operation_id", cp.CreatedByOperationID, "covered_generation", o.CoveredGeneration,
		"usage_attempt_id", m.AttemptID, "attempt_generation", o.AttemptGeneration,
		"attempt_dispatch_ordinal", o.AttemptOrdinal, "summary_dispatch_ordinal", o.SummaryOrdinal,
		"same_operation", o.SameOperation, "order_basis", o.Basis, "predates_checkpoint", o.Predates)
}
