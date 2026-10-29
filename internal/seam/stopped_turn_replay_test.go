package seam

import "testing"

// A turn stopped before any reply is left out of replay; a turn stopped with
// partial text stays as a pair, and completed turns are unchanged.
func TestDropUnansweredStoppedTurnsKeepsPairs(t *testing.T) {
	user := func(text string) WorkingTurn { return WorkingTurn{Role: WorkingTurnUser, Content: TextContent(text)} }
	reply := func(text string) WorkingTurn {
		return WorkingTurn{Sequence: 1, Role: WorkingTurnAssistant, Content: TextContent(text)}
	}
	entries := []TranscriptEntry{
		{MessageID: "done", Outcome: OutcomeCompleted, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("hi"), reply("hello")}}},
		{MessageID: "silent", Outcome: OutcomeCancelled, PartialCommitted: true, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("write a story")}}},
		{MessageID: "partial", Outcome: OutcomeCancelled, PartialCommitted: true, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("write a poem"), reply("Roses")}}},
	}
	out, dropped := DropUnansweredStoppedTurns(entries)
	if dropped != 1 || len(out) != 2 || out[0].MessageID != "done" || out[1].MessageID != "partial" {
		t.Fatalf("replay = %+v (dropped %d), want done and partial", out, dropped)
	}
	if len(entries) != 3 {
		t.Fatalf("input entries changed: %d", len(entries))
	}
}
