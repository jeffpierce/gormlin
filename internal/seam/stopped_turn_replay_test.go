package seam

import "testing"

// What this shows (gormlin_bugs:360): a turn stopped before any reply keeps
// the operator's message in replay, closed by the host's stop marker on the
// assistant side; a turn stopped with partial text stays as it was, and
// completed turns are unchanged. Five of Jeff's messages on 2026-12-08 were
// lost to the old drop.
func TestStoppedTurnsKeepTheOperatorsMessage(t *testing.T) {
	user := func(text string) WorkingTurn { return WorkingTurn{Role: WorkingTurnUser, Content: TextContent(text)} }
	reply := func(text string) WorkingTurn {
		return WorkingTurn{Sequence: 1, Role: WorkingTurnAssistant, Content: TextContent(text)}
	}
	entries := []TranscriptEntry{
		{MessageID: "done", Outcome: OutcomeCompleted, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("hi"), reply("hello")}}},
		{MessageID: "silent", Outcome: OutcomeCancelled, PartialCommitted: true, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("why are my messages queuing")}}},
		{MessageID: "partial", Outcome: OutcomeCancelled, PartialCommitted: true, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{user("write a poem"), reply("Roses")}}},
		{MessageID: "legacy", Outcome: OutcomeCancelled, PartialCommitted: true, Input: TextContent("old shape, no working turns")},
	}
	out, marked := MarkUnansweredStoppedTurns(entries)
	if marked != 2 || len(out) != 4 {
		t.Fatalf("marked %d of %d entries, want 2 of 4", marked, len(out))
	}
	silent := out[1].WorkingTurns.Turns
	if len(silent) != 2 || silent[0].Content.Blocks[0].Text != "why are my messages queuing" {
		t.Fatalf("stopped turn lost the operator's message: %+v", silent)
	}
	if silent[1].Role != WorkingTurnAssistant || silent[1].Sequence != 1 || silent[1].Content.Blocks[0].Text != StoppedTurnMarker {
		t.Fatalf("stopped turn not closed by the assistant-side marker: %+v", silent[1])
	}
	if out[3].Response == nil || out[3].Response.Blocks[0].Text != StoppedTurnMarker || out[3].Input.Blocks[0].Text != "old shape, no working turns" {
		t.Fatalf("legacy stopped entry = %+v", out[3])
	}
	if len(out[2].WorkingTurns.Turns) != 2 || out[2].WorkingTurns.Turns[1].Content.Blocks[0].Text != "Roses" {
		t.Fatalf("partial reply changed: %+v", out[2].WorkingTurns.Turns)
	}
	if len(entries[1].WorkingTurns.Turns) != 1 || entries[3].Response != nil {
		t.Fatal("the durable entries were changed; replay must work on a copy")
	}
}
