package palace

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A missing id and a missing database each say so, and neither is a stale generation.
func TestMemoryOperatorNamesMissingMemoryAndDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	cause := func(err error) (seam.TypedError, string) {
		var typed seam.TypedError
		if !errors.As(err, &typed) {
			t.Fatalf("not typed: %v", err)
		}
		return typed, typed.UnderlyingCause.Type
	}

	_, err = store.ReadMemory(ctx, "main", 999999)
	if typed, c := cause(err); c != causeMemoryNotFound || typed.Code == seam.CodeGenerationStale || !strings.Contains(typed.Message, "memory 999999 does not exist in main") {
		t.Fatalf("get missing id = %v", err)
	}
	del := seam.PalaceMemoryMutation{CommandID: "d1", Database: "main", Action: "delete", Memory: seam.PalaceMemory{ID: 999999}}
	if _, err = store.MutateMemory(ctx, del); err == nil || !strings.Contains(err.Error(), "memory 999999 does not exist in main") {
		t.Fatalf("delete missing id = %v", err)
	}
	if _, err = store.ReadMemory(ctx, "nope", 1); err == nil {
		t.Fatal("read of uncatalogued database succeeded")
	} else if typed, c := cause(err); c != causeDatabaseNotCatalogued || typed.Code != seam.CodeRouteUnavailable || !strings.Contains(typed.Message, `database "nope" does not exist`) {
		t.Fatalf("get uncatalogued = %v", err)
	}
	if err = os.Remove(filepath.Join(dir, "main.gob")); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReadMemory(ctx, "main", 1); err == nil {
		t.Fatal("read with missing snapshot succeeded")
	} else if _, c := cause(err); c != causeSnapshotFileMissing {
		t.Fatalf("get missing snapshot = %v", err)
	}
}
