package message

import "github.com/jeffpierce/gormlin/internal/seam"

// replayHistory is the detached provider-view replay shared by dispatch and
// idle estimation. Canonical entries, including stopped attempts, stay intact.
func replayHistory(transcript seam.Transcript) (seam.Transcript, int, seam.OrphanRepair, int) {
	completed := make([]seam.TranscriptEntry, 0, len(transcript.Entries))
	for _, entry := range transcript.Entries {
		if entry.Outcome == seam.OutcomeCompleted || entry.PartialCommitted {
			completed = append(completed, entry)
		}
	}
	excluded := len(transcript.Entries) - len(completed)
	closed, repair := seam.CloseOrphanedToolCalls(completed)
	replay, dropped := seam.DropUnansweredStoppedTurns(closed)
	transcript.Entries = replay
	return transcript, excluded, repair, dropped
}
