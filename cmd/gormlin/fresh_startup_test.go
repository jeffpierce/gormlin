package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerhost"
)

func freshStartupLedger(t *testing.T, root string) *ledger.Ledger {
	t.Helper()
	db, err := ledger.Open(context.Background(), filepath.Join(root, "ledger", "gormlin-ledger.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db
}

func freshStartupConfig(t *testing.T, db *ledger.Ledger, root string, fresh bool) *config.Authority {
	t.Helper()
	options := config.InitialSeedOptions{FreshEmptyProviders: fresh}
	seed, _, err := config.SeedWithOptions(config.Flags{DataRoot: root}, options, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthorityWithOptions(context.Background(), db, seed, options, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	return authority
}

// Protect the additive first-seed boundary: a composition option must not
// silently convert saved legacy intent or a deliberately supplied bootstrap.
func TestFreshStartupSeedBoundary(t *testing.T) {
	for _, scenario := range []string{"fresh", "explicit-file", "legacy-import", "existing-legacy"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			if scenario == "explicit-file" {
				if err := os.WriteFile(filepath.Join(root, "gormlin.json"), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			db := freshStartupLedger(t, root)
			if scenario == "existing-legacy" {
				freshStartupConfig(t, db, root, false)
			}
			a := freshStartupConfig(t, db, root, scenario != "legacy-import")
			snapshot := a.Current()
			if scenario == "fresh" {
				if !config.IsFreshEmptyProviderConfiguration(snapshot.Config) || len(snapshot.Config.Bindings) != 0 {
					t.Fatal("fresh seed was not empty normalized state")
				}
				// Simulate restart after the committed seed, before key creation.
				b := freshStartupConfig(t, db, root, true)
				if b.Current().Revision != snapshot.Revision || !config.IsFreshEmptyProviderConfiguration(b.Current().Config) {
					t.Fatal("restart changed initial seed")
				}
			} else if snapshot.Config.Providers != nil || snapshot.Config.ProviderOrigin != "" || len(snapshot.Config.Bindings) == 0 {
				t.Fatal("legacy seed or saved state was replaced")
			}
		})
	}
}

// Protect the observed setup gap without exercising a credential observer,
// native executable, provider network request or enrolled source.
func TestFreshStartupEmptyRuntimeAndUnprotectedKey(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("native provider startup fixture runs on Windows")
	}
	ctx := context.Background()
	root := t.TempDir()
	db := freshStartupLedger(t, root)
	a := freshStartupConfig(t, db, root, true)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	resources, options, err := openHostProviderResources(ctx, a, db, cliFlags{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resources == nil || resources.NativeExecutable() != "" || options.CodexExecutable != "" {
		t.Fatal("empty graph acquired native ownership")
	}
	if _, err := os.Stat(filepath.Join(root, "providers", "native-homes")); !os.IsNotExist(err) {
		t.Fatalf("empty graph prepared native home storage: %v", err)
	}
	defer resources.Close(ctx)
	if _, err := providerhost.Bootstrap(ctx, resources, a, options); err != nil {
		t.Fatal(err)
	}
	diagnostic := resources.Runtime.Diagnostics()
	if diagnostic.Held || diagnostic.ActiveBindings != 0 || diagnostic.ActiveRevision != a.Current().Revision {
		t.Fatalf("empty runtime not qualified: %+v", diagnostic)
	}
	if history, err := credentialauthority.HasDurableHistory(ctx, db); err != nil || history {
		t.Fatalf("empty bootstrap observed credentials: %v %v", history, err)
	}
	before, err := openProviderFingerprintKey(ctx, a, a.Current(), db, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := openProviderFingerprintKey(ctx, a, a.Current(), db, false)
	if err != nil {
		t.Fatal(err)
	}
	first, firstErr := before.Current(ctx)
	second, secondErr := after.Current(ctx)
	if firstErr != nil || secondErr != nil || first.ID == "" || first.ID != second.ID {
		t.Fatalf("unprotected fingerprint source changed across opens: %q %q %v %v", first.ID, second.ID, firstErr, secondErr)
	}
	if _, err := os.Stat(filepath.Join(root, "providers", "fingerprint.key")); !os.IsNotExist(err) {
		t.Fatalf("unprotected startup wrote a private key file: %v", err)
	}
}

func TestFreshStartupHistoryDoesNotRequireKeyFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("native provider startup fixture runs on Windows")
	}
	ctx := context.Background()
	root := t.TempDir()
	db := freshStartupLedger(t, root)
	a := freshStartupConfig(t, db, root, true)
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Old failed receipts remain readable without recreating a private key file.
	_, err = tx.Exec(ctx, `INSERT INTO credential_resolution_receipts(receipt_id,credential_reference_id,config_revision,outcome,receipt_json,created_at) VALUES('failed','reference','1','failed','{}','2026-09-20T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := openProviderFingerprintKey(ctx, a, a.Current(), db, false); err != nil {
		t.Fatalf("historical credential receipt held unprotected startup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "providers", "fingerprint.key")); !os.IsNotExist(err) {
		t.Fatal("unprotected startup wrote a private key file")
	}
}
