package contextplan

import "github.com/jeffpierce/gormlin/internal/seam"

// applyCheckpointCoverage runs only after the saved summary is qualified.
func applyCheckpointCoverage(out seam.DispatchRequest, cp *seam.ContextCheckpoint) seam.DispatchRequest {
	entries := make([]seam.TranscriptEntry, 0, len(out.History.Entries))
	for _, e := range out.History.Entries {
		if e.ConversationGeneration <= cp.CoveredGeneration {
			continue
		}
		if cp.WorkingOperationID != "" && e.OperationID == cp.WorkingOperationID && e.WorkingTurns != nil {
			seq := projectSequence(*e.WorkingTurns, cp.CoveredWorkingSequence)
			e.WorkingTurns = &seq
			e.HostPromptAppends = seam.LiveHostPromptAppends(e.HostPromptAppends, e.WorkingTurns)
		}
		entries = append(entries, compactEntry(e))
	}
	out.History.Entries = entries
	if out.WorkingTurns != nil {
		// WorkingOperationID matches the operation identity in the accepted
		// command envelope; otherwise it may only apply to matching history.
		if cp.WorkingOperationID != "" && cp.WorkingOperationID == out.Command.OperationID {
			seq := projectSequence(*out.WorkingTurns, cp.CoveredWorkingSequence)
			out.WorkingTurns = &seq
			out.HostPromptAppends = seam.LiveHostPromptAppends(out.HostPromptAppends, out.WorkingTurns)
		} else {
			seq := *out.WorkingTurns
			seq.Turns = append([]seam.WorkingTurn(nil), seq.Turns...)
			out.WorkingTurns = &seq
		}
	}
	return out
}
