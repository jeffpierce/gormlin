//go:build !palacescale

package palace

// journal_checkpoint_onlock_temp_test.go - the on-lock checkpoint (Close,
// copy_forward, create...) encodes into a temp of its own, like the off-lock
// one: the name matches the per-attempt pattern, and a failed rename removes
// it. The held-open case is the Windows file next to this one.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func onLockCopyForward(store *Store, command string, id int64) error {
	_, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{CommandID: command, Database: "main", Action: "copy_forward",
		Memory: seam.PalaceMemory{ID: id}})
	return err
}

// TestOnLockCheckpointTempIsPerAttempt: two on-lock checkpoints rename two
// different temps, each named <db>.<sequence>-<16 hex>.gob.checkpoint.tmp in the
// store directory (the suffix Open's cleanup removes and Backup skips), and
// neither is left behind.
func TestOnLockCheckpointTempIsPerAttempt(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	id := engineTestSave(t, store, "save", "subject", "body")
	var sources []string
	t.Cleanup(func() { renameSnapshot = os.Rename })
	renameSnapshot = func(from, to string) error {
		sources = append(sources, from)
		return os.Rename(from, to)
	}
	for _, command := range []string{"one", "two"} {
		if err := onLockCopyForward(store, command, id); err != nil {
			t.Fatalf("copy_forward %s: %v\n%s", command, err, logs.String())
		}
	}
	if len(sources) != 2 || sources[0] == sources[1] {
		t.Fatalf("want two different on-lock temps, got %v", sources)
	}
	for _, source := range sources {
		if filepath.Dir(source) != dir || !checkpointTempName.MatchString(filepath.Base(source)) || !strings.HasSuffix(source, checkpointTempSuffix) {
			t.Fatalf("on-lock temp %s is not a per-attempt checkpoint temp in %s", source, dir)
		}
	}
	if left, err := filepath.Glob(filepath.Join(dir, "main.*.tmp")); err != nil || len(left) != 0 {
		t.Fatalf("committed on-lock checkpoints left temps %v, %v", left, err)
	}
}

// TestOnLockCheckpointFailedRenameRemovesItsTemp: a rename that fails keeps
// its ERROR (with the real cause), removes the temp (no WARN: nothing held
// it), and the next on-lock checkpoint commits.
func TestOnLockCheckpointFailedRenameRemovesItsTemp(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	id := engineTestSave(t, store, "save", "subject", "body")
	blocked := errors.New("test: rename blocked")
	t.Cleanup(func() { renameSnapshot = os.Rename })
	renameSnapshot = func(string, string) error { return blocked }
	if err := onLockCopyForward(store, "fails", id); err == nil {
		t.Fatal("a copy_forward whose snapshot rename failed succeeded")
	}
	renameSnapshot = os.Rename
	text := logs.String()
	if !strings.Contains(text, `level=ERROR msg="palace checkpoint failed"`) || !strings.Contains(text, `error="test: rename blocked"`) ||
		strings.Contains(text, "palace checkpoint temp file not removed") {
		t.Fatalf("want the failure ERROR with its cause and no WARN:\n%s", checkpointLines(text))
	}
	if left, err := filepath.Glob(filepath.Join(dir, "main.*.tmp")); err != nil || len(left) != 0 {
		t.Fatalf("the failed rename left temps %v, %v", left, err)
	}
	if err := onLockCopyForward(store, "after", id); err != nil {
		t.Fatalf("the next on-lock checkpoint: %v\n%s", err, checkpointLines(logs.String()))
	}
}

// blockCheckpointRename makes every on-lock snapshot rename fail with a
// distinctive error until the returned func (also run at cleanup) restores
// os.Rename. Tests using it are not parallel: renameSnapshot is a package var.
func blockCheckpointRename(t *testing.T) (error, func()) {
	t.Helper()
	blocked := errors.New("test: checkpoint rename blocked")
	restore := func() { renameSnapshot = os.Rename }
	t.Cleanup(restore)
	renameSnapshot = func(string, string) error { return blocked }
	return blocked, restore
}

// requireNoCheckpointTemps fails when dir holds any main.*.tmp (the old fixed
// main.gob.tmp or a per-attempt main.<seq>-<hex>.gob.checkpoint.tmp).
func requireNoCheckpointTemps(t *testing.T, dir string) {
	t.Helper()
	if left, err := filepath.Glob(filepath.Join(dir, "main.*.tmp")); err != nil || len(left) != 0 {
		t.Fatalf("checkpoint temps left in the store dir (glob main.*.tmp): %v, %v", left, err)
	}
}

// requireCheckpointErrorWith: the on-lock checkpoint failure ERROR for trigger
// carries cause's text, so the real cause reaches the log.
func requireCheckpointErrorWith(t *testing.T, logs, trigger string, cause error) {
	t.Helper()
	line := regexp.MustCompile(`level=ERROR msg="palace checkpoint failed" .*trigger=` + trigger + ` off_lock=false error="` + regexp.QuoteMeta(cause.Error()) + `"`)
	if !line.MatchString(logs) {
		t.Fatalf("the checkpoint failure ERROR did not carry %q:\n%s", cause, checkpointLines(logs))
	}
}
