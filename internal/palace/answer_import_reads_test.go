package palace

// answer_import_reads_test.go - the browser answer import reads the disk once:
// its first read is the published engine, the readback is the verify
// (gormlin_bugs:580). The failure paths keep their reasons and still evict.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func answerReadsStore(t *testing.T) (context.Context, *Store, *lockedBuffer, string) {
	t.Helper()
	ctx, logs, dir := context.Background(), &lockedBuffer{}, t.TempDir()
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	for i := range 5 {
		if _, err := store.Set(ctx, "main", seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("n%d", i), Content: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, store, logs, dir
}

func answerReadsInput(op, message, content string) seam.PalaceAnswerImport {
	in := seam.PalaceAnswerImport{Source: seam.RetainedAnswerSource{PrincipalID: "p", ConversationID: "c", OperationID: op, MessageID: message},
		Subject: browserAnswerSubject, Content: content, ObservedURL: "https://example.com/a"}
	in.SourceKey, in.PayloadDigest = answerSourceKey(in.Source), answerPayloadDigest(in)
	return in
}

func mustFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return raw
}

func TestAnswerImportReadsTheDiskOnce(t *testing.T) {
	ctx, store, logs, _ := answerReadsStore(t)
	before := logs.String()
	in := answerReadsInput("o1", "m1", "an imported answer")
	receipt, err := store.ImportAnswer(ctx, "main", in)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.TrimPrefix(logs.String(), before)
	if got := strings.Count(out, "palace answer snapshot read"); got != 1 {
		t.Fatalf("a first import read the snapshot %d times, want 1 (the readback):\n%s", got, out)
	}
	if strings.Contains(out, "palace engine loaded from disk") || !strings.Contains(out, "first_read=published") || !strings.Contains(out, "readback_read=true") {
		t.Fatalf("the first read was not the published engine:\n%s", out)
	}
	if store.mu.TryLock() {
		store.mu.Unlock()
	} else {
		t.Fatal("ImportAnswer returned with the Store lock held")
	}
	if !strings.Contains(out, "lock_held_ms=") {
		t.Fatalf("no lock hold reported:\n%s", out)
	}

	before = logs.String()
	again, err := store.ImportAnswer(ctx, "main", in)
	if err != nil {
		t.Fatal(err)
	}
	out = strings.TrimPrefix(logs.String(), before)
	if again.MemoryID != receipt.MemoryID || again.ReceiptID != receipt.ReceiptID || again.SavedAt != receipt.SavedAt {
		t.Fatalf("the repeat import returned %+v, want the first receipt %+v", again, receipt)
	}
	if strings.Contains(out, "palace answer snapshot read") || strings.Contains(out, "palace engine loaded from disk") || !strings.Contains(out, "readback_read=false") {
		t.Fatalf("a duplicate import read the disk:\n%s", out)
	}
	if got, err := store.Get(ctx, "main", receipt.MemoryID); err != nil || got.Subject != browserAnswerSubject {
		t.Fatalf("the imported memory: %+v, %v", got, err)
	}
}

func TestAnswerImportReloadsAnExternalChangeOnce(t *testing.T) {
	ctx, store, logs, dir := answerReadsStore(t)
	snapshot, journal := filepath.Join(dir, "main.gob"), filepath.Join(dir, "main.gob.wal")
	oldSnapshot, oldJournal := mustFileBytes(t, snapshot), mustFileBytes(t, journal)
	first := answerReadsInput("o1", "m1", "first answer")
	if _, err := store.ImportAnswer(ctx, "main", first); err != nil {
		t.Fatal(err)
	}
	// Someone puts the database back as it was before the import.
	if err := os.WriteFile(snapshot, oldSnapshot, 0o600); err != nil {
		t.Fatal(err)
	}
	if oldJournal != nil {
		if err := os.WriteFile(journal, oldJournal, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := logs.String()
	if _, err := store.ImportAnswer(ctx, "main", answerReadsInput("o2", "m2", "second")); err != nil {
		t.Fatal(err)
	}
	out := strings.TrimPrefix(logs.String(), before)
	if strings.Count(out, "palace database files changed outside the store; engine reloaded") != 1 || strings.Count(out, "palace answer snapshot read") != 1 {
		t.Fatalf("an external change was not one reload plus the readback:\n%s", out)
	}

}

func TestAnswerImportCachedImportMissingOnDisk(t *testing.T) {
	ctx, store, logs, dir := answerReadsStore(t)
	snapshot, journal := filepath.Join(dir, "main.gob"), filepath.Join(dir, "main.gob.wal")
	oldSnapshot, oldJournal := mustFileBytes(t, snapshot), mustFileBytes(t, journal)
	in := answerReadsInput("o1", "m1", "first answer")
	if _, err := store.ImportAnswer(ctx, "main", in); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapshot, oldSnapshot, 0o600); err != nil {
		t.Fatal(err)
	}
	if oldJournal != nil {
		if err := os.WriteFile(journal, oldJournal, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := store.ImportAnswer(ctx, "main", in)
	if err == nil || !strings.Contains(err.Error(), "cached answer import is absent from disk") {
		t.Fatalf("err = %v, want the cached import missing from disk", err)
	}
	if !strings.Contains(logs.String(), "reason=cached_import_missing_on_disk") {
		t.Fatalf("no reason logged:\n%s", logs.String())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.engines["main"] != nil {
		t.Fatal("the failure did not evict the cache")
	}
}

func TestAnswerImportIdentityChangedAndConflict(t *testing.T) {
	ctx, store, logs, dir := answerReadsStore(t)
	in := answerReadsInput("o1", "m1", "first answer")
	if _, err := store.ImportAnswer(ctx, "main", in); err != nil {
		t.Fatal(err)
	}
	conflict := answerReadsInput("o1", "m-other", "a different payload")
	if _, err := store.ImportAnswer(ctx, "main", conflict); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("conflict err = %v", err)
	}
	if !strings.Contains(logs.String(), "reason=source_or_payload_conflict") {
		t.Fatalf("no conflict reason logged:\n%s", logs.String())
	}
	store.mu.Lock()
	kept := store.engines["main"] != nil
	engine := store.engines["main"]
	store.mu.Unlock()
	if !kept {
		t.Fatal("a source conflict evicted the cache; it never did")
	}

	renamed := cloneSnapshot(engine)
	renamed.Name = "elsewhere"
	if _, err := encodeSnapshotFile(filepath.Join(dir, "main.gob"), renamed); err != nil {
		t.Fatal(err)
	}
	_, err := store.ImportAnswer(ctx, "main", answerReadsInput("o9", "m9", "after the swap"))
	if err == nil || !strings.Contains(err.Error(), "database identity changed") {
		t.Fatalf("err = %v, want the identity change", err)
	}
	if !strings.Contains(logs.String(), "reason=database_identity_changed") {
		t.Fatalf("no identity reason logged:\n%s", logs.String())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.engines["main"] != nil {
		t.Fatal("the identity failure did not evict the cache")
	}
}

func TestAnswerImportWriteFailureEvictsAndPublishesNothing(t *testing.T) {
	ctx, store, logs, dir := answerReadsStore(t)
	store.mu.Lock()
	base := store.engines["main"]
	memories, imports := len(base.Memories), len(base.BrowserImports)
	store.mu.Unlock()
	// The checkpoint's snapshot rename fails. A directory at the old fixed temp
	// name (main.gob.tmp) no longer blocks anything: every checkpoint attempt
	// writes a temp of its own (checkpointTempPath).
	_, unblock := blockCheckpointRename(t)
	_, err := store.ImportAnswer(ctx, "main", answerReadsInput("o1", "m1", "never saved"))
	if err == nil || !strings.Contains(err.Error(), "answer storage write") {
		t.Fatalf("err = %v, want a write failure", err)
	}
	if !strings.Contains(logs.String(), "step=write") {
		t.Fatalf("no write step logged:\n%s", logs.String())
	}
	if len(base.Memories) != memories || len(base.BrowserImports) != imports {
		t.Fatalf("the failed import wrote the published engine: %d memories, %d imports", len(base.Memories), len(base.BrowserImports))
	}
	store.mu.Lock()
	evicted := store.engines["main"] == nil
	store.mu.Unlock()
	if !evicted {
		t.Fatal("a failed write did not evict the cache")
	}
	unblock()
	requireNoCheckpointTemps(t, dir)
	if _, err := store.ImportAnswer(ctx, "main", answerReadsInput("o1", "m1", "never saved")); err != nil {
		t.Fatalf("the import after the failure: %v", err)
	}
}

func TestAnswerImportsRaceReadersUnderTheRaceDetector(t *testing.T) {
	ctx, store, _, _ := answerReadsStore(t)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if _, err := store.Recent(ctx, "main", 10); err != nil {
						t.Error(err)
						return
					}
				}
			}
		}()
	}
	for i := range 6 {
		if _, err := store.ImportAnswer(ctx, "main", answerReadsInput(fmt.Sprintf("o%d", i), fmt.Sprintf("m%d", i), fmt.Sprintf("answer %d", i))); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
	store.mu.Lock()
	defer store.mu.Unlock()
	if got := len(store.engines["main"].BrowserImports); got != 6 {
		t.Fatalf("%d imports published, want 6", got)
	}
}
