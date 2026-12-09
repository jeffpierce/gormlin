package conversation

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStreamWorkReplaySelectedPostingsAtPinnedCut(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, _, err := files.AppendMessage(ctx, Message{ConversationID: id, MessageID: string(seam.NewOpaqueID()), Content: json.RawMessage(`{"blocks":[]}`)}, 2, "user", string(seam.NewOpaqueID())); err != nil {
		t.Fatal(err)
	}
	pin, _ := writerIndexPin(t, files, id, true)
	queries := []transcriptIndexQuery{
		{Posting: transcriptIndexByKind, Key: "message"},
		{Posting: transcriptIndexByGeneration, Generation: 1},
	}
	var got []string
	report, err := streamWorkReplay(ctx, pin, queries, func(line transcriptFileLine, loc transcriptIndexLocator) error {
		got = append(got, loc.EntryID)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != operationMessageEntryID(id, req.OperationID, 1, "user") ||
		got[1] != operationMessageEntryID(id, req.OperationID, 1, "assistant") || got[2] != resultEntryID(id, req.OperationID, 1) {
		t.Fatalf("stream order/membership = %v", got)
	}
	if report.LinesDecoded != 3 || report.TranscriptBytesDecoded == 0 || report.SelectedEntries != 3 {
		t.Fatalf("stream receipt counters = %+v", report)
	}

	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("{")); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	torn, _ := writerIndexPin(t, files, id, false)
	_, err = streamWorkReplay(ctx, torn, queries, func(transcriptFileLine, transcriptIndexLocator) error { return nil })
	if sidecarCause(err) != transcriptIndexTailIncomplete {
		t.Fatalf("strict stream tail refusal = %v", err)
	}
	t.Logf("streamed %d selected lines (%d decoded bytes) in append order; excluded provisional message and refused torn tail with %s", report.LinesDecoded, report.TranscriptBytesDecoded, sidecarCause(err))
}
