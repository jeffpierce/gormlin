package seam

import "testing"

// A turn stopped during thinking has only its user turn; replay must close it
// with the notice so the provider does not merge it into the next message.
func TestMarkStoppedTurnsClosesOnlyCancelledEntries(t *testing.T) {
	stopped := WorkingTurnSequence{Turns: []WorkingTurn{{Sequence: 0, Role: WorkingTurnUser, Content: TextContent("write a story")}}}
	finished := WorkingTurnSequence{Turns: []WorkingTurn{
		{Sequence: 0, Role: WorkingTurnUser, Content: TextContent("hi")},
		{Sequence: 1, Role: WorkingTurnAssistant, Content: TextContent("hello")},
	}}
	entries := []TranscriptEntry{
		{Outcome: OutcomeCompleted, WorkingTurns: &finished},
		{Outcome: OutcomeCancelled, PartialCommitted: true, WorkingTurns: &stopped},
	}
	out, marked := MarkStoppedTurns(entries)
	if marked != 1 || len(out[0].WorkingTurns.Turns) != 2 {
		t.Fatalf("marked = %d, completed turns = %d; want 1 and 2", marked, len(out[0].WorkingTurns.Turns))
	}
	turns := out[1].WorkingTurns.Turns
	if len(turns) != 2 || turns[1].Role != WorkingTurnUser || turns[1].Sequence != 1 || turns[1].Content.Blocks[0].Text != StoppedTurnNotice {
		t.Fatalf("stopped entry replay = %+v, want the user turn then the notice", turns)
	}
	if len(stopped.Turns) != 1 {
		t.Fatalf("durable working turns changed: %+v", stopped.Turns)
	}
}
