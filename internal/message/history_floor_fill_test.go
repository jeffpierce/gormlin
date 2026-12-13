package message

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type transcriptRangeFixture struct {
	entries []seam.TranscriptEntry
}

func (r transcriptRangeFixture) LoadTranscriptRange(context.Context, seam.Conversation, int, int) ([]seam.TranscriptEntry, error) {
	return r.entries, nil
}

func TestFillHistoryFloorMatchesFullReloadAndSendsShortRangeAsRead(t *testing.T) {
	conversation := seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 6}
	entry := func(generation int) seam.TranscriptEntry {
		return seam.TranscriptEntry{ConversationGeneration: generation, MessageID: seam.OpaqueID(string(rune('a' + generation))),
			Input: seam.TextContent("input"), Response: ptrContent(seam.TextContent("response")), Outcome: seam.OutcomeCompleted}
	}
	all := []seam.TranscriptEntry{entry(3), entry(4), entry(5), entry(6)}
	checkpoint := &seam.ContextCheckpoint{ID: "summary", CoveredGeneration: 3, Method: seam.ContextSummaryMethod, Summary: "covers three"}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job := &dispatchJob{op: &opState{operationID: "operation"}}
	partial := seam.Transcript{Conversation: conversation, Entries: append([]seam.TranscriptEntry(nil), all[2:]...), HistoryFloor: 5}
	filled, err := a.fillHistoryFloor(context.Background(), job, partial, transcriptRangeFixture{entries: all[:2]}, checkpoint, "summary_changed")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(filled.Entries, all) {
		t.Fatalf("filled history = %#v, full reload = %#v", filled.Entries, all)
	}

	job = &dispatchJob{op: &opState{operationID: "operation"}}
	partial = seam.Transcript{Conversation: conversation, Entries: append([]seam.TranscriptEntry(nil), all[2:]...), HistoryFloor: 5}
	filled, err = a.fillHistoryFloor(context.Background(), job, partial, transcriptRangeFixture{entries: all[:1]}, checkpoint, "summary_changed")
	if err != nil || len(filled.Entries) != 3 || filled.Entries[0].ConversationGeneration != 3 {
		t.Fatalf("short range: err = %v, entries = %+v; want the read entry before the rest", err, filled.Entries)
	}
}

func TestProjectedHistoryDropsBoundaryEarlierThanMissingFloor(t *testing.T) {
	conversation := seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 5}
	entry := func(generation int) seam.TranscriptEntry {
		return seam.TranscriptEntry{ConversationGeneration: generation, Outcome: seam.OutcomeCompleted,
			Input: seam.TextContent("turn " + string(rune('0'+generation)))}
	}
	req := seam.DispatchRequest{Command: seam.SendCommand{ConversationID: conversation.ConversationID}, History: seam.Transcript{
		Conversation: conversation, HistoryFloor: 3, Entries: []seam.TranscriptEntry{entry(2), entry(4), entry(5)},
	}}
	checkpoint := &seam.ContextCheckpoint{ID: "summary", ConversationID: conversation.ConversationID,
		CoveredGeneration: 3, Method: seam.ContextSummaryMethod, Summary: "covers through turn three"}
	projected, _, err := contextplan.ProjectWithCompatibility(req, checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(projected.History.Entries) != 2 || projected.History.Entries[0].ConversationGeneration != 4 ||
		projected.History.Entries[1].ConversationGeneration != 5 {
		t.Fatalf("sent generations = %+v, want only [4 5] after the summary's floor", projected.History.Entries)
	}
}
