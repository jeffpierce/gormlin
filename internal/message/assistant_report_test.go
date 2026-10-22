package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOrdinaryReportSelectsOnlyFinalTurnFromEndTurnAttempt(t *testing.T) {
	working := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted input")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("pre-tool progress")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("tool result")},
		{Sequence: 3, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("final answer")},
	}}
	report := ordinaryFinalAssistantReport(working, 3)
	if report == nil || report.Kind != seam.AssistantReportWorkingTurn || report.WorkingTurnSequence == nil || *report.WorkingTurnSequence != 3 {
		t.Fatalf("final report=%+v, want exact final assistant sequence 3", report)
	}
	if stale := ordinaryFinalAssistantReport(working, 4); stale != nil {
		t.Fatalf("report selected a turn before final dispatch start: %+v", stale)
	}
}

func TestCompletedWithoutQualifiedReportIsExplicitlyUnavailable(t *testing.T) {
	job := &dispatchJob{binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	report := completedAssistantReport(job, seam.DispatchOutcome{})
	if report == nil || report.Kind != seam.AssistantReportUnavailable || report.WorkingTurnSequence != nil || len(report.ProviderItemIDs) != 0 {
		t.Fatalf("unqualified completed report=%+v, want explicit unavailable reference", report)
	}
}

func TestSequencedSinkKeepsProviderItemBoundaries(t *testing.T) {
	_, sink := newTestSink()
	first, second := "item-a", "item-b"
	for sequence, item := range []string{first, second} {
		id := item
		var phase *string
		if sequence == 1 {
			value := "final_answer"
			phase = &value
		}
		if err := sink.Emit(seam.StreamEvent{Sequence: int64(sequence), EventType: seam.StreamContentDelta,
			ProviderItemID: &id, ProviderPhase: phase, Delta: ptrContent(seam.TextContent(item))}); err != nil {
			t.Fatal(err)
		}
	}
	blocks := sink.drainContent()
	if len(blocks) != 2 || blocks[0].ProviderItemID != first || blocks[1].ProviderItemID != second || blocks[1].ProviderPhase != "final_answer" {
		t.Fatalf("provider item boundaries lost: %+v", blocks)
	}
}

func ptrContent(content seam.Content) *seam.Content { return &content }
