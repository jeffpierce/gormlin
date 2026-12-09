package conversation

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"
)

func writerIndexPin(t *testing.T, files *TranscriptFiles, id string, strict bool) (transcriptIndexPin, transcriptIndexReadReport) {
	t.Helper()
	requirement := transcriptIndexTolerant
	if strict {
		requirement = transcriptIndexStrict
	}
	pin, report, err := files.acquireTranscriptIndex(context.Background(), id, transcriptIndexReadOptions{Requirement: requirement})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pin.Close(); err != nil {
			t.Error(err)
		}
	})
	return pin, report
}

func TestWriterIndexCutAndRetry(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	path, _, _ := files.path("empty")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	empty, _ := writerIndexPin(t, files, "empty", true)
	for _, section := range []transcriptIndexSection{transcriptIndexEntriesSection, transcriptIndexPostingsSection, transcriptIndexCommittedSection,
		transcriptIndexCatalogSection, transcriptIndexSummarySection, transcriptIndexInboxSection, transcriptIndexDiscordSection, transcriptIndexEvidenceSection, historyIndexSection} {
		raw, _, err := empty.ReadSectionPage(ctx, section, "")
		if err != nil || !json.Valid(raw) {
			t.Fatalf("empty section %s: %v (%s)", section, err, raw)
		}
	}
	old, _ := writerIndexPin(t, files, id, true)
	first, err := commitPairCore(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := NewTranscriptFiles(files.root)
	if err != nil {
		t.Fatal(err)
	}
	req.TranscriptFiles = reopened
	retried, err := commitPairCore(ctx, req)
	if err != nil || first.NewHead != retried.NewHead {
		t.Fatalf("retry: original %+v retry %+v err %v", first.NewHead, retried.NewHead, err)
	}
	pin, report := writerIndexPin(t, reopened, id, true)
	if report.TranscriptBytesRead != 0 || report.LinesDecoded != 0 || pin.Metadata().Binding.LastOrdinal != 6 {
		t.Fatalf("reopened cut %+v report %+v", pin.Metadata(), report)
	}
	loc, found, _, err := pin.Locate(ctx, operationMessageEntryID(id, req.OperationID, 1, "assistant"))
	if err != nil || !found {
		t.Fatalf("assistant locate: %v %v", found, err)
	}
	member, _, err := transcriptIndexCommittedMembership(ctx, pin, loc)
	if err != nil || member != 5 {
		t.Fatalf("membership = %d, %v", member, err)
	}
	if _, found, _, err := old.Locate(ctx, loc.EntryID); err != nil || found {
		t.Fatalf("old cut sees new entry: %v %v", found, err)
	}
	req.AssistantMessage.Content = json.RawMessage(`{"blocks":[]}`)
	if _, err := commitPairCore(ctx, req); err == nil {
		t.Fatal("conflicting retry accepted")
	}
	t.Logf("empty sections qualified; reopened cut ordinal=%d decoded=%d; assistant publication=%d; exact retry and conflict verified", pin.Metadata().Binding.LastOrdinal, report.LinesDecoded, member)
}

func TestWriterIndexManagedSuffixAndTornRepair(t *testing.T) {
	ctx := context.Background()
	files, id, _ := localCommitFixture(t)
	old, _ := writerIndexPin(t, files, id, true)
	oldCut := old.Metadata()
	fact := func(entry string) transcriptFileLine {
		return transcriptFileLine{EntryID: entry, Kind: factKinds, Fact: FactPlan, At: time.Now(), Value: json.RawMessage(`{"n":1}`)}
	}

	failing := failTranscriptSync(t)
	failing.Store(true)
	for _, entry := range []string{"delayed-1", "delayed-2"} {
		if _, err := files.appendLine(id, fact(entry)); err != nil {
			t.Fatal(err)
		}
	}
	waitSyncRetryDone(t, files, id)
	live, _ := writerIndexPin(t, files, id, true)
	if live.Metadata().DurableBytes != oldCut.DurableBytes || live.Metadata().Binding.LastOrdinal != oldCut.Binding.LastOrdinal+2 {
		t.Fatalf("live/durable cuts %+v, before %+v", live.Metadata(), oldCut)
	}
	if _, found, _, err := old.Locate(ctx, "delayed-1"); err != nil || found {
		t.Fatalf("old cut sees delayed append: %v %v", found, err)
	}
	failing.Store(false)
	reopened, err := NewTranscriptFiles(files.root)
	if err != nil {
		t.Fatal(err)
	}
	part, report := writerIndexPin(t, reopened, id, true)
	suffix := part.Metadata().CapturedEOF - oldCut.CapturedEOF
	if report.SuffixBytes != suffix || report.TranscriptBytesDecoded != suffix || report.LinesDecoded != 2 {
		t.Fatalf("suffix=%d report=%+v", suffix, report)
	}

	write, truncate := transcriptFileWrite, transcriptFileTruncate
	rollback := errors.New("fixture rollback failed")
	transcriptFileWrite = func(file *os.File, raw []byte) (int, error) {
		i := bytes.IndexByte(raw, '\n') + 1
		return file.Write(raw[:i+(len(raw)-i)/2]) // short nil write with a complete line and a partial line
	}
	transcriptFileTruncate = func(*os.File, int64) error { return rollback }
	t.Cleanup(func() { transcriptFileWrite, transcriptFileTruncate = write, truncate })
	messages := []Message{
		{ConversationID: id, MessageID: "copied-user", Generation: 1, Role: "user", Content: json.RawMessage(`{"blocks":[]}`)},
		{ConversationID: id, MessageID: "copied-assistant", Generation: 1, Role: "assistant", Content: json.RawMessage(`{"blocks":[]}`)},
	}
	_, err = reopened.AppendCopiedMessages(ctx, id, messages)
	transcriptFileWrite, transcriptFileTruncate = write, truncate
	var attempt *TranscriptAppendError
	if !errors.As(err, &attempt) || !attempt.MayHaveWritten || !errors.Is(err, rollback) || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write/rollback outcome: %v", err)
	}
	torn, recovery := writerIndexPin(t, reopened, id, false)
	if torn.Metadata().Tail.Cause != transcriptIndexTailIncomplete || recovery.LinesDecoded != 1 {
		t.Fatalf("torn recovery cut=%+v report=%+v", torn.Metadata(), recovery)
	}
	_, _, err = reopened.acquireTranscriptIndex(ctx, id, transcriptIndexReadOptions{Requirement: transcriptIndexStrict})
	if sidecarCause(err) != transcriptIndexTailIncomplete {
		t.Fatalf("strict torn cut returned %v", err)
	}
	if _, err = reopened.AppendCopiedMessages(ctx, id, messages); err != nil {
		t.Fatal(err)
	}
	newest, _ := writerIndexPin(t, reopened, id, true)
	if newest.Metadata().Binding.LastOrdinal != part.Metadata().Binding.LastOrdinal+2 {
		t.Fatalf("retry lost or repeated copied lines: %+v", newest.Metadata())
	}
	loc, found, _, err := torn.Locate(ctx, messageEntryID(id, 1, "user"))
	if err != nil || !found {
		t.Fatalf("surviving copied line absent: %v %v", found, err)
	}
	if _, _, err = torn.ReadLine(ctx, loc); err != nil {
		t.Fatalf("old pin across repair: %v", err)
	}
	t.Logf("managed restart decoded %d bytes across %d lines; failed rollback reconciled %d complete line and repaired verified torn bytes", suffix, report.LinesDecoded, recovery.LinesDecoded)
}

func TestWriterIndexLegacyReadErrorIsNotTornTail(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "corrupt-gzip"
	path, tid, _ := files.path(id)
	var compressed bytes.Buffer
	zip := gzip.NewWriter(&compressed)
	if _, err := zip.Write([]byte("{partial")); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	raw := compressed.Bytes()
	raw[len(raw)-8] ^= 1 // Damage the checksum while retaining the partial output.
	if err := os.WriteFile(path+gzSuffix, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTranscriptFile(path, id, tid); !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("tolerant legacy loader returned %v", err)
	}
	t.Log("partial gzip output with a checksum error was refused as I/O failure")
}

type writerReadinessLog struct {
	slog.Handler
	id    string
	check func()
}

func (l writerReadinessLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == transcriptSidecarRebuildMessage && r.Level == slog.LevelWarn {
		var id string
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "conversation_id" {
				id = a.Value.String()
			}
			return true
		})
		if id == l.id {
			l.check()
		}
	}
	return l.Handler.Handle(ctx, r)
}

func TestWriterIndexColdCommitLockScope(t *testing.T) {
	files, id, req := localCommitFixture(t)
	path, _, _ := files.path(id)
	if err := os.Remove(transcriptSidecarPath(path)); err != nil {
		t.Fatal(err)
	}
	cold, err := NewTranscriptFiles(files.root)
	if err != nil {
		t.Fatal(err)
	}
	req.TranscriptFiles = cold
	observed := 0
	original := slog.Default()
	t.Cleanup(func() { slog.SetDefault(original) })
	slog.SetDefault(slog.New(writerReadinessLog{Handler: slog.NewTextHandler(io.Discard, nil), id: id, check: func() {
		observed++
		for _, mu := range []*sync.Mutex{&cold.convEntry(id).state, &cold.convEntry(id).commit} {
			if !mu.TryLock() {
				t.Error("cold commit prepared while holding a conversation lock")
			} else {
				mu.Unlock()
			}
		}
		finishWithin(t, 5*time.Second, "unrelated append during cold commit rebuild", func() {
			if err := cold.AppendFact(context.Background(), "unrelated", FactPlan, true); err != nil {
				t.Error(err)
			}
		})
	}}))
	if _, err := commitPairCore(context.Background(), req); err != nil || observed != 1 {
		t.Fatalf("cold commit: %v rebuilds=%d", err, observed)
	}
	t.Log("one cold commit rebuild held neither conversation lock; unrelated append completed during readiness")
}
