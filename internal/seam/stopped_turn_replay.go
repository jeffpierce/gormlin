package seam

// StoppedTurnMarker closes a turn the operator stopped before any reply. It
// is written on the assistant side, so the stopped message stays a complete
// user/assistant pair and the operator's next message arrives as its own turn
// instead of merging into it (the 2026-10-28 failure that once dropped these
// turns). Adapted from gormlin-app's interrupted-turn marker: "Stop" means
// stop doing more, never forget what was said (gormlin:266).
const StoppedTurnMarker = "[Turn stopped by the operator before I replied. Their message above was " +
	"received; no tools ran and nothing was said in this turn. Their next message says what to do now.]"

// MarkUnansweredStoppedTurns returns a detached copy of entries in which each
// cancelled entry holding no assistant content keeps its user message and gets
// StoppedTurnMarker as its reply, and the number marked. A stopped entry with
// partial reply text or tool calls already is a pair and is unchanged. The
// durable transcript is untouched.
func MarkUnansweredStoppedTurns(entries []TranscriptEntry) ([]TranscriptEntry, int) {
	out := make([]TranscriptEntry, 0, len(entries))
	marked := 0
	for _, e := range entries {
		if e.Outcome == OutcomeCancelled && !hasAssistantContent(e) {
			e = withStoppedMarker(e)
			marked++
		}
		out = append(out, e)
	}
	return out, marked
}

func withStoppedMarker(e TranscriptEntry) TranscriptEntry {
	marker := TextContent(StoppedTurnMarker)
	if e.WorkingTurns != nil {
		seq := *e.WorkingTurns
		seq.Turns = append([]WorkingTurn(nil), seq.Turns...)
		next := uint64(0)
		if n := len(seq.Turns); n > 0 {
			next = seq.Turns[n-1].Sequence + 1
		}
		seq.Turns = append(seq.Turns, WorkingTurn{Sequence: next, Role: WorkingTurnAssistant, Content: marker})
		e.WorkingTurns = &seq
		return e
	}
	e.Response = &marker
	return e
}

func hasAssistantContent(e TranscriptEntry) bool {
	if e.WorkingTurns != nil {
		for _, t := range e.WorkingTurns.Turns {
			if t.Role == WorkingTurnAssistant && len(t.Content.Blocks) > 0 {
				return true
			}
		}
		return false
	}
	return e.Response != nil && len(e.Response.Blocks) > 0
}
