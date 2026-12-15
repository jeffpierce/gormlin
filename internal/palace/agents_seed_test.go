package palace

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEnsureAgentsDatabaseCreatesOnceAndPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(t.Context(), dir, "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	if err := store.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, _, err := store.Databases(t.Context())
	if err != nil || len(first) != 2 || first[0].Name != "agents" {
		t.Fatalf("seed catalog: %+v, %v", first, err)
	}
	reopened, err := Open(t.Context(), dir, "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, reopened)
	if err := reopened.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, _, err := reopened.Databases(t.Context())
	if err != nil || len(again) != 2 || again[0] != first[0] {
		t.Fatalf("reopen changed agents catalog: %+v, %v", again, err)
	}
	if _, err := reopened.CreateDatabase(t.Context(), seam.PalaceDatabaseCreate{CommandID: "another-agents", Name: "agents"}); err == nil {
		t.Fatal("seed turned an existing agents database into a new creation")
	}
}

func TestEnsureAgentsDatabaseRefusesMissingExistingSnapshot(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(t.Context(), dir, "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	if err := store.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agents.gob")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(t.Context()); err == nil {
		t.Fatal("missing catalogued agents snapshot was accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("seed recreated missing existing snapshot: %v", err)
	}
}
