package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// This source-only fixture makes the configuration ledger path unusable before
// bootstrap. The saved profile list is imported into the native catalog during
// composition; the six populated Palace snapshots remain the call's read source.
func TestNativeProfileBootstrapReadsSixRolesWithLedgerUnavailable(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	root := t.TempDir()
	dbNames := []string{"person_store", "shared_store", "about_store", "project_store", "session_store", "handoff_store"}
	profiles := []seam.PalaceProfile{{Name: "agent", Databases: dbNames, Standing: true,
		Roles: &seam.PalaceBootstrapScope{Personal: dbNames[0], Shared: dbNames[1], About: dbNames[2],
			Project: dbNames[3], Sessions: dbNames[4], Handoff: dbNames[5]}}}

	store, err := palacestore.Open(ctx, filepath.Join(root, "palace"), dbNames[0], log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, name := range dbNames[1:] {
		if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + name, Name: name}); err != nil {
			t.Fatalf("CreateDatabase(%s): %v", name, err)
		}
	}
	markers := []string{"personal marker", "shared marker", "about marker", "project marker", "session marker", "handoff marker"}
	for i, name := range dbNames {
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "save-" + name, Database: name, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: markers[i], Content: markers[i] + " body"}}); err != nil {
			t.Fatalf("MutateMemory(%s): %v", name, err)
		}
	}

	configRoot := filepath.Join(root, "config")
	if err := os.MkdirAll(configRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	configLedger, err := ledger.Open(ctx, filepath.Join(configRoot, "gormlin.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := configLedger.Migrate(ctx); err != nil {
		_ = configLedger.Close()
		t.Fatal(err)
	}
	seed := config.Defaults()
	seed.DataRoot = configRoot
	seed.PalaceProfiles = profiles
	authority, err := config.OpenAuthority(ctx, configLedger, seed, log)
	if err != nil {
		_ = configLedger.Close()
		t.Fatal(err)
	}
	defer authority.Close()
	authority.Close()
	if err := configLedger.Close(); err != nil {
		t.Fatal(err)
	}
	ledgerPath := configLedger.Path()
	if err := os.Rename(ledgerPath, ledgerPath+".saved"); err != nil {
		t.Fatalf("preserve fixture ledger: %v", err)
	}
	if err := os.Mkdir(ledgerPath, 0o700); err != nil {
		t.Fatalf("make ledger path unavailable: %v", err)
	}
	if tx, err := configLedger.BeginRead(ctx); err == nil {
		_ = tx.Close()
		t.Fatal("fixture expected BeginRead to fail while its former database path is a directory")
	}
	if _, err := authority.Read(ctx); err == nil {
		t.Fatal("fixture expected authority.Read to fail while its ledger path is a directory")
	}

	wiring := composePalaceBootstrap(store, authority, log)
	if !wiring.profilesWired || wiring.service == nil {
		t.Fatalf("native profile service was not wired: %+v", wiring)
	}
	response, err := wiring.service.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "agent"})
	if err != nil {
		t.Fatalf("Bootstrap with unavailable ledger path: %v", err)
	}
	if response.ProfileRevision == 0 || !response.Complete || len(response.Recent) != 1 || response.Recent[0].Subject != markers[0] ||
		len(response.Shared) != 1 || response.Shared[0].Subject != markers[1] || len(response.About) != 1 || response.About[0].Subject != markers[2] ||
		len(response.Project) != 1 || response.Project[0].Subject != markers[3] || len(response.Sessions) != 1 || response.Sessions[0].Subject != markers[4] ||
		response.Handoff == nil || response.Handoff.Subject != markers[5] {
		t.Fatalf("six-role native readback did not match the populated Palace stores: %+v", response)
	}
}
