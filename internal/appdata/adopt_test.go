package appdata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestAdoptSnapshotsProfileAndDoesNotReplaceInitializedTarget(t *testing.T) {
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	ctx := context.Background()
	base := t.TempDir()
	source := filepath.Join(base, "legacy-profile")
	target := filepath.Join(base, "release-profile")
	if err := os.MkdirAll(filepath.Join(source, "ledger"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "unknown.bin"), []byte{0, 1, 2, 255}, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "private.json"), []byte(`{"kept":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(source, filepath.FromSlash(profileLedgerRelativePath))
	profile, err := ledger.Open(ctx, dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = profile.Close() })
	write, err := profile.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := write.Exec(ctx, `CREATE TABLE adoption_rows (value INTEGER NOT NULL)`); err != nil {
		_ = write.Rollback()
		t.Fatal(err)
	}
	if _, err := write.Exec(ctx, `INSERT INTO adoption_rows(value) VALUES (7)`); err != nil {
		_ = write.Rollback()
		t.Fatal(err)
	}
	if err := write.Commit(); err != nil {
		t.Fatal(err)
	}
	mainDBBefore, err := hashFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	writerCtx, stopWriter := context.WithCancel(ctx)
	writerDone := make(chan error, 1)
	go func() {
		for value := 8; value < 108; value++ {
			if writerCtx.Err() != nil {
				writerDone <- nil
				return
			}
			tx, err := profile.BeginWrite(writerCtx)
			if err != nil {
				if writerCtx.Err() != nil {
					writerDone <- nil
				} else {
					writerDone <- err
				}
				return
			}
			if _, err := tx.Exec(writerCtx, `INSERT INTO adoption_rows(value) VALUES (?)`, value); err != nil {
				_ = tx.Rollback()
				writerDone <- err
				return
			}
			if err := tx.Commit(); err != nil {
				writerDone <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
		writerDone <- nil
	}()
	time.Sleep(10 * time.Millisecond)

	receipt, err := Adopt(ctx, Options{SourceRoot: source, TargetRoot: target})
	stopWriter()
	if writerErr := <-writerDone; writerErr != nil {
		t.Fatal(writerErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Outcome != "copied" || receipt.FileCount != 3 || receipt.ByteCount == 0 {
		t.Fatalf("adoption receipt = %+v", receipt)
	}
	if receipt.LedgerBackup == nil || receipt.LedgerBackup.IntegrityCheck != "ok" {
		t.Fatalf("ledger snapshot receipt = %+v", receipt.LedgerBackup)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("source ledger no longer exists: %v", err)
	}
	mainDBAfter, err := hashFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if mainDBBefore != mainDBAfter {
		t.Fatalf("SQLite main file changed across read-only snapshot: before=%s after=%s", mainDBBefore, mainDBAfter)
	}
	for _, rel := range []string{"unknown.bin", "private.json"} {
		if _, err := os.Stat(filepath.Join(target, rel)); err != nil {
			t.Fatalf("copied file %s: %v", rel, err)
		}
	}
	unknown, err := os.ReadFile(filepath.Join(target, "unknown.bin"))
	if err != nil || string(unknown) != string([]byte{0, 1, 2, 255}) {
		t.Fatalf("unknown file bytes = %v, err=%v", unknown, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(target, "private.json"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("private file mode = %o, want 600", info.Mode().Perm())
		}
	}
	copyLedger, err := ledger.Open(ctx, filepath.Join(target, filepath.FromSlash(profileLedgerRelativePath)), nil)
	if err != nil {
		t.Fatal(err)
	}
	read, err := copyLedger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := read.QueryRow(ctx, `SELECT count(*) FROM adoption_rows`).Scan(&rows); err != nil {
		_ = read.Close()
		_ = copyLedger.Close()
		t.Fatal(err)
	}
	if err := read.Close(); err != nil {
		t.Fatal(err)
	}
	if err := copyLedger.Close(); err != nil {
		t.Fatal(err)
	}
	if rows < 1 {
		t.Fatalf("snapshot row count = %d", rows)
	}
	marker := filepath.Join(target, "initialized.marker")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	retry, err := Adopt(ctx, Options{SourceRoot: source, TargetRoot: target})
	if err != nil || retry.Outcome != "recovered_published_copy" || retry.CopyID != receipt.CopyID {
		t.Fatalf("second adoption receipt=%+v err=%v", retry, err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "keep" {
		t.Fatalf("initialized target marker = %q, err=%v", data, err)
	}
	t.Logf("outcome=%s files=%d bytes=%d tree_sha256=%s rows=%d source_main_unchanged=true sqlite_integrity=%s",
		receipt.Outcome, receipt.FileCount, receipt.ByteCount, receipt.TreeSHA256, rows, receipt.LedgerBackup.IntegrityCheck)
}

func TestInterruptedTargetParkCanBeRestoredBeforeRetry(t *testing.T) {
	target := filepath.Join(t.TempDir(), "release-profile")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "operator-note.txt")
	if err := os.WriteFile(marker, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	parked, err := parkTarget(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target remained published after parking: err=%v", err)
	}
	if err := restoreParkedTarget(target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "preserve" {
		t.Fatalf("restored target content=%q err=%v parked=%q", data, err, parked)
	}
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
