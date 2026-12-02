//go:build !palacescale

package palace

// journal_checkpoint_temp_test.go - every checkpoint attempt encodes into a
// temp of its own (journal_checkpoint_temp.go), its removal returns the real
// error, a failed removal is one WARN, and an abandoned or committed
// checkpoint leaves no temp behind when nothing holds it.

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var checkpointTempName = regexp.MustCompile(`^main\.\d+-[0-9a-f]{16}\.gob\.checkpoint\.tmp$`)

// TestCheckpointTempPathIsPerAttemptAndNeverADatabase: two attempts at one
// sequence get different names, both in the store directory, both ending in
// the suffix Open's cleanup and Backup match, neither ending in .gob.
func TestCheckpointTempPathIsPerAttemptAndNeverADatabase(t *testing.T) {
	dir := t.TempDir()
	a, b := checkpointTempPath(dir, "main", 42), checkpointTempPath(dir, "main", 42)
	if a == b {
		t.Fatalf("two attempts share the temp name %s", a)
	}
	for _, path := range []string{a, b} {
		name := filepath.Base(path)
		if filepath.Dir(path) != dir || !checkpointTempName.MatchString(name) || !strings.HasPrefix(name, "main.42-") ||
			!strings.HasSuffix(name, ".gob.checkpoint.tmp") || strings.HasSuffix(name, ".gob") {
			t.Fatalf("bad checkpoint temp path %s", path)
		}
	}
}

// TestRemoveCheckpointTempReturnsTheRealError: a missing temp is fine, a file
// is removed, and a removal the filesystem refuses (here a non-empty
// directory, which fails on every platform) comes back as the os error.
func TestRemoveCheckpointTempReturnsTheRealError(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing"+checkpointTempSuffix)
	if err := removeCheckpointTemp(missing); err != nil {
		t.Fatalf("a missing temp: %v", err)
	}
	file := filepath.Join(dir, "file"+checkpointTempSuffix)
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeCheckpointTemp(file); err != nil {
		t.Fatalf("a plain temp: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the temp is still there: %v", err)
	}
	stuck := filepath.Join(dir, "stuck"+checkpointTempSuffix)
	if err := os.MkdirAll(filepath.Join(stuck, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := removeCheckpointTemp(stuck)
	var pathErr *fs.PathError
	if err == nil || !errors.As(err, &pathErr) || pathErr.Path != stuck {
		t.Fatalf("want the os error naming %s, got %v", stuck, err)
	}
	if _, statErr := os.Stat(stuck); statErr != nil {
		t.Fatalf("the refused temp should remain: %v", statErr)
	}
}

// TestCheckpointTempLeftWarnsOnce: nil logs nothing; an error is one WARN
// with the database, trigger, path, real error and effect.
func TestCheckpointTempLeftWarnsOnce(t *testing.T) {
	var logs syncBuffer
	store := &Store{log: slog.New(slog.NewTextHandler(&logs, nil))}
	store.checkpointTempLeft("main", "close", "p", nil)
	if logs.String() != "" {
		t.Fatalf("a removed temp logged: %s", logs.String())
	}
	store.checkpointTempLeft("main", "close", "main.7-00.gob.checkpoint.tmp", errors.New("sharing violation"))
	want := `level=WARN msg="palace checkpoint temp file not removed" module=palace operation=checkpoint database=main ` +
		`trigger=close path=main.7-00.gob.checkpoint.tmp error="sharing violation" ` +
		`effect="left on disk; later checkpoints use new temp names; removed at the next Open"`
	if text := logs.String(); strings.Count(text, "level=WARN") != 1 || !strings.Contains(text, want) {
		t.Fatalf("want one WARN %s\ngot %s", want, text)
	}
	(*Store)(nil).checkpointTempLeft("main", "close", "p", errors.New("no store")) // no panic
}

// TestCheckpointAttemptsUseTheirOwnTemps: a pin-clash abandon removes its
// temp, the next checkpoint encodes into a different name and commits, and
// no checkpoint temp remains in the directory.
func TestCheckpointAttemptsUseTheirOwnTemps(t *testing.T) {
	store, dir, logs, _, id := cohortTrimStore(t)
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", id)
	<-held
	setCheckpointFloor(store, 1<<40)
	first := globCheckpointTemps(t, dir)
	carryPinClash(t, store)
	close(release)
	store.ckpt.wg.Wait()
	if left := globCheckpointTemps(t, dir); len(first) != 1 || len(left) != 0 || strings.Count(logs.String(), "palace checkpoint abandoned") != 1 {
		t.Fatalf("want one temp while encoding and none after the abandon: %v then %v\n%s", first, left, checkpointLines(logs.String()))
	}

	var mu sync.Mutex
	var second []string
	store.mu.Lock()
	store.ckpt.hook = func(at, _ string) error {
		if at == "encoded" {
			mu.Lock()
			found, _ := filepath.Glob(filepath.Join(dir, "*"+checkpointTempSuffix)) // a bad pattern is the only error; the check below sees none found
			second = append(second, found...)
			mu.Unlock()
		}
		return nil
	}
	store.mu.Unlock()
	setCheckpointFloor(store, 1)
	engineTestSave(t, store, "next", "next", "an append past the limit starts the next checkpoint")
	store.ckpt.wg.Wait()
	setCheckpointFloor(store, 1<<40)
	mu.Lock()
	defer mu.Unlock()
	if len(second) != 1 || second[0] == first[0] || !checkpointTempName.MatchString(filepath.Base(second[0])) {
		t.Fatalf("the next attempt should encode into a name of its own: first %v, next %v", first, second)
	}
	if left := globCheckpointTemps(t, dir); len(left) != 0 || strings.Contains(logs.String(), "temp file not removed") {
		t.Fatalf("a temp was left or warned about: %v\n%s", left, checkpointLines(logs.String()))
	}
	if !strings.Contains(logs.String(), "palace checkpoint trimmed embedding receipts") {
		t.Fatalf("the next checkpoint did not commit:\n%s", checkpointLines(logs.String()))
	}
}

// carryPinClash, while a cohortTrimStore checkpoint is held, commits m-pinned's
// receipt again under its own key with the clock stepped back a second: a
// carried receipt that holds test-embed's pin without superseding it, so the
// checkpoint is abandoned (pinClash). An embed under another model no longer
// does that: the model is in the receipt key (embeddingReceiptKey).
func carryPinClash(t *testing.T, store *Store) {
	t.Helper()
	engine, _ := publishedNow(store, "main")
	key := receiptKeyOf(t, engine, "m-pinned")
	stepped := engine.EmbeddingReceipts[key]
	at, err := time.Parse(time.RFC3339Nano, stepped.SavedAt)
	if err != nil {
		t.Fatal(err)
	}
	stepped.SavedAt = at.Add(-time.Second).Format(time.RFC3339Nano)
	commitReceipt(t, store, key, stepped)
}

func globCheckpointTemps(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, "*"+checkpointTempSuffix))
	if err != nil {
		t.Fatal(err)
	}
	return found
}
