package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestColdLatestMetaDerivesLegacyOwnerFromResult(t *testing.T) {
	root := t.TempDir()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	const id = "legacy-meta"
	path, transcript, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	line := transcriptFileLine{Version: transcriptFileVersion, EntryID: "legacy-result", Kind: "result",
		ConversationID: id, TranscriptID: transcript, OperationID: "op", At: time.Now().UTC(),
		Result: json.RawMessage(`{"standing_agent_id":"agent:legacy"}`)}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	var meta ConversationMeta
	found, err := files.ReadFact(context.Background(), id, factMeta, &meta)
	if err != nil || !found || meta.RootID != id || meta.Title != "" {
		t.Fatalf("cold legacy meta = %+v found=%t err=%v; want root %q", meta, found, err, id)
	}
}

func TestTranscriptReadAtRequiresRequestedBytes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		n, want      int
		err, wantErr error
	}{
		{name: "complete", n: 4, want: 4},
		{name: "short without error", n: 3, want: 4, wantErr: io.ErrUnexpectedEOF},
		{name: "short EOF", n: 3, want: 4, err: io.EOF, wantErr: io.ErrUnexpectedEOF},
		{name: "other error", n: 3, want: 4, err: os.ErrPermission, wantErr: os.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := transcriptReadAtError(tc.n, tc.want, tc.err); !errors.Is(got, tc.wantErr) || got == nil != (tc.wantErr == nil) {
				t.Fatalf("transcriptReadAtError = %v, want %v", got, tc.wantErr)
			}
		})
	}
}

func TestHistoricalWakeDropsBodiesAfterTheirUserLine(t *testing.T) {
	assistants := map[string][]transcriptFileLine{"op": {{EntryID: "assistant", Kind: "message"}}, "": {{EntryID: "copied", Kind: "message"}}}
	results := map[string]transcriptFileLine{"op": {EntryID: "result", Kind: "result"}, "": {EntryID: "copied-result", Kind: "result"}}
	dropPairedBodies("op", assistants, results)
	if len(assistants) != 1 || len(results) != 1 || assistants[""] == nil {
		t.Fatalf("past operation bodies retained: assistants=%d results=%d", len(assistants), len(results))
	}
	dropPairedBodies("", assistants, results)
	if len(assistants) != 0 || len(results) != 0 {
		t.Fatalf("copied-history bodies retained: assistants=%d results=%d", len(assistants), len(results))
	}
}

func TestHistoricalSnapshotReadsWhileTranscriptStateLockIsHeld(t *testing.T) {
	_, files := tailFixture(t, "wake-lock-free-snapshot", 1, 0, 0)
	id := "wake-lock-free-snapshot"
	_, transcript, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	unlock := files.lockConv(id, "test_hold_state")
	type outcome struct {
		stats transcriptScanStats
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		stats, err := files.scanTranscriptNewest(context.Background(), id, transcript, "lock_free_test", time.Time{}, func(transcriptFileLine, bool) bool { return false })
		done <- outcome{stats, err}
	}()
	select {
	case got := <-done:
		unlock()
		if got.err != nil || got.stats.stop != "visitor" || got.stats.lockWait != 0 {
			t.Fatalf("snapshot scan = %+v, err=%v", got.stats, got.err)
		}
	case <-time.After(500 * time.Millisecond):
		unlock()
		got := <-done
		t.Fatalf("snapshot waited on transcript state lock: stats=%+v err=%v", got.stats, got.err)
	}
}

func TestWakeLookupFindsHeadCommittedCopiedMessage(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "copied-wake"
	created := time.Now().UTC()
	item := seam.InboxItem{ItemID: "wake-item", SourceRef: "teams:copied:delivery"}
	messages := []Message{
		{MessageID: "user", ConversationID: id, Generation: 1, Role: "user", CreatedAt: created,
			Content: json.RawMessage(`{"text":"hello"}`), InboxItems: []seam.InboxItem{item}},
		{MessageID: "assistant", ConversationID: id, Generation: 1, Role: "assistant", CreatedAt: created.Add(time.Second),
			Content: json.RawMessage(`{"text":"answer"}`)},
	}
	if _, err := files.AppendCopiedMessages(context.Background(), id, messages); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(context.Background(), id, factHead, Head{ConversationID: id, HeadID: "head", Generation: 1,
		MessageID: "assistant", CommittedAt: created.Add(2 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	wake, err := (&Store{transcriptFiles: files}).ReadTranscriptWake(context.Background(), seam.OpaqueID(id), item.SourceRef)
	if err != nil || wake == nil || wake.WorkOriginID != item.ItemID || wake.Result != nil {
		t.Fatalf("copied wake = %+v err=%v; want head-committed wake without a result", wake, err)
	}
}

func TestHistoricalWakeLogsWhenMarginStopsTheScan(t *testing.T) {
	_, files := tailFixture(t, "wake-margin", 1, 0, 0)
	id := "wake-margin"
	logs := captureLog(t)
	_, stats, err := files.historicalWakeStats(context.Background(), id, "absent-source", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if stats.stop != "visitor" {
		t.Fatalf("scan stop = %q, want visitor at the time margin", stats.stop)
	}
	records := logs.records("conversation transcript scan stopped at time bound")
	if len(records) != 1 || records[0]["source_ref"] != "absent-source" || records[0]["cause"] != "line_older_than_margin" {
		t.Fatalf("margin receipt = %v", records)
	}
}
