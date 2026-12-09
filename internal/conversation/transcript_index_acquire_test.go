package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func dispatchGenerations(entries []seam.TranscriptEntry) []int {
	out := make([]int, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.ConversationGeneration)
	}
	return out
}

func expectedLegacyDispatch(t *testing.T, files *TranscriptFiles, id seam.OpaqueID, floor int) seam.Transcript {
	t.Helper()
	legacy, _, err := loadTranscriptAfter(context.Background(), string(id), int64(floor), files)
	if err != nil {
		t.Fatal(err)
	}
	out, err := transcriptToSeam(legacy)
	if err != nil {
		t.Fatal(err)
	}
	out.HistoryFloor = floor
	return out
}

func awaitDispatchSidecar(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, err := os.Stat(transcriptSidecarPath(path))
		if err == nil && len(backgroundTranscriptRebuilds) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("dispatch sidecar rebuild did not finish")
}

func TestOrdinaryDispatchBuildsSidecarThenReturnsSameFloorHistory(t *testing.T) {
	const turns, floor = 30, 27
	dir := t.TempDir()
	writeProfileTranscript(t, dir, 0, turns, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	id := seam.OpaqueID(profileConversationID(0))
	path, _, err := files.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	want := expectedLegacyDispatch(t, files, id, floor)
	first, err := store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Entries, want.Entries) || first.HistoryFloor != floor {
		t.Fatalf("initial fallback differs from legacy: got %d entries floor %d, want %d floor %d", len(first.Entries), first.HistoryFloor, len(want.Entries), floor)
	}
	awaitDispatchSidecar(t, path)
	second, err := store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second.Entries, want.Entries) || second.HistoryFloor != floor {
		t.Fatalf("indexed result differs from legacy floor selection: got %v floor %d, want %v floor %d", dispatchGenerations(second.Entries), second.HistoryFloor, dispatchGenerations(want.Entries), floor)
	}
	if got := dispatchGenerations(second.Entries); !reflect.DeepEqual(got, []int{27, 28, 29, 30}) {
		t.Fatalf("indexed generations = %v, want newest covered and all newer", got)
	}
	if err := files.AppendFact(context.Background(), string(id), "dispatch-test", true); err != nil {
		t.Fatal(err)
	}
	third, err := store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	if err != nil || !reflect.DeepEqual(third.Entries, want.Entries) {
		t.Fatalf("dispatch after managed append = %v, error %v", dispatchGenerations(third.Entries), err)
	}
	catchUps := 0
	for _, record := range logs.records(transcriptIndexReadMessage) {
		if record["sidecar"] == "catch_up" && record["level"] == "DEBUG" {
			catchUps++
		}
	}
	if catchUps == 0 {
		t.Fatalf("managed append did not produce a DEBUG catch-up receipt: %v", logs.records(transcriptIndexReadMessage))
	}
	if len(logs.records("conversation dispatch history index fallback")) != 1 {
		t.Fatalf("fallback receipts = %v, want one initial fallback", logs.records("conversation dispatch history index fallback"))
	}
}

func TestOrdinaryDispatchCorruptSidecarWarnsAndReturnsLegacyHistory(t *testing.T) {
	const floor = 3
	dir := t.TempDir()
	writeProfileTranscript(t, dir, 1, 5, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	id := seam.OpaqueID(profileConversationID(1))
	path, _, err := files.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	want := expectedLegacyDispatch(t, files, id, floor)
	first, err := store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Entries) != len(want.Entries) {
		t.Fatalf("initial result has %d entries, legacy has %d", len(first.Entries), len(want.Entries))
	}
	awaitDispatchSidecar(t, path)
	if err := os.WriteFile(transcriptSidecarPath(path), []byte("broken index"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	got, err := store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Entries, want.Entries) || got.HistoryFloor != want.HistoryFloor {
		t.Fatalf("corrupt-index fallback differs from legacy: got %v floor %d, want %v floor %d", dispatchGenerations(got.Entries), got.HistoryFloor, dispatchGenerations(want.Entries), want.HistoryFloor)
	}
	if records := logs.records("conversation dispatch history index fallback"); len(records) != 1 || records[0]["cause"] == "" || records[0]["read_id"] == "" {
		t.Fatalf("corrupt-index fallback receipt = %v", records)
	}
}

func TestNonDispatchAcquisitionRemainsUnavailable(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = files.acquireTranscriptIndex(context.Background(), "other-reader", transcriptIndexReadOptions{
		Reason: "committed_projection", Requirement: transcriptIndexTolerant,
	})
	if sidecarCause(err) != transcriptIndexUnavailable {
		t.Fatalf("non-dispatch acquisition error = %v, want transcriptIndexUnavailable", err)
	}
}

func TestDispatchIndexAppendRaceNeverFailsLegacyRead(t *testing.T) {
	const floor = 5
	dir := t.TempDir()
	writeProfileTranscript(t, dir, 2, 10, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	id := seam.OpaqueID(profileConversationID(2))
	path, transcriptID, err := files.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: newUUID(), Kind: "fact",
		ConversationID: string(id), TranscriptID: transcriptID, Fact: "dispatch-race", Value: json.RawMessage("true")})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		<-start
		file, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if e == nil {
			_, e = file.Write(append(line, '\n'))
			e = errors.Join(e, file.Sync(), file.Close())
		}
		done <- e
	}()
	close(start)
	if _, err = store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor); err != nil {
		t.Fatalf("dispatch read failed during append: %v", err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
