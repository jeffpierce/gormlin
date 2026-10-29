package seam

// StoppedTurnNotice is the only text Gormlin adds to replay for a turn that
// was stopped before its reply finished. It states a host fact, so the model
// neither answers the stopped request as part of the next message nor reads a
// partial reply as finished. It does not name who stopped the turn, because a
// cancelled turn's cause (operator Stop or host shutdown) is not retained.
const StoppedTurnNotice = "Gormlin: this turn was stopped before the reply finished."

// MarkStoppedTurns returns a detached copy of entries in which every cancelled
// entry's working turns end with a user turn carrying StoppedTurnNotice, and
// the number of entries marked. Without the notice, a turn stopped before any
// reply text replays as a bare user turn that the provider merges with the
// next message. The durable transcript is untouched.
func MarkStoppedTurns(entries []TranscriptEntry) ([]TranscriptEntry, int) {
	out := entries
	marked := 0
	for i, e := range entries {
		if e.Outcome != OutcomeCancelled || e.WorkingTurns == nil {
			continue
		}
		if marked == 0 {
			out = append([]TranscriptEntry(nil), entries...)
		}
		w := *e.WorkingTurns
		w.Turns = append([]WorkingTurn(nil), w.Turns...)
		seq := uint64(0)
		if n := len(w.Turns); n > 0 {
			seq = w.Turns[n-1].Sequence + 1
		}
		w.Turns = append(w.Turns, WorkingTurn{Sequence: seq, Role: WorkingTurnUser, Content: TextContent(StoppedTurnNotice)})
		out[i].WorkingTurns = &w
		marked++
	}
	return out, marked
}
