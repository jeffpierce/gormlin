package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Staging (write, sync, metadata) happens outside the in-process gate; only
// the recheck and rename wait for it. With the gate held, the stage is fully
// written and the destination is untouched until the gate is released.
func TestStagedWriteHoldsGateOnlyToPublish(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	unlock, err := beginMutation(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- stagedWrite(context.Background(), path, []byte("new"), false, nil) }()
	staged := false
	for deadline := time.Now().Add(5 * time.Second); !staged && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		stages, _ := filepath.Glob(filepath.Join(dir, ".gormlin-fs-*"))
		for _, s := range stages {
			if data, _ := os.ReadFile(s); string(data) == "new" {
				staged = true
			}
		}
	}
	if !staged {
		unlock()
		t.Fatal("stage was not written while the gate was held")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("published while the gate was held: %v", err)
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "new" {
		t.Fatalf("content %q", data)
	}
}

// A failed directory flush after a rename is reported as uncertain, not as
// "nothing changed".
func TestSyncParentFailureIsUncertain(t *testing.T) {
	var uncertain *publicationUncertain
	err := syncParent(filepath.Join(t.TempDir(), "missing", "f"))
	if !errors.As(err, &uncertain) {
		t.Fatalf("err = %v, want publicationUncertain", err)
	}
}
