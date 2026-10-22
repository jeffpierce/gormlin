package config

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// Observe real cold-open upgrade of an existing config, including its durable
// far-side state and replay. No provider process or user profile is involved.
func TestObserveLegacyNativeInstallationColdOpenPreservesHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	oldExecutable := filepath.Join(root, "OpenAI", "Codex", "bin", "old-version", "codex.exe")
	seed := Defaults().WithDataRoot(root)
	sources := map[string]string{}
	for _, binding := range seed.Bindings {
		sources[string(binding.Coordinate.AccountID)] = "source-" + string(binding.Coordinate.AccountID)
	}
	preview, err := PreviewProviderImport(Snapshot{Config: seed, Revision: 1}, ProviderImportOptions{SourceIDs: sources, CodexExecutable: oldExecutable})
	if err != nil {
		t.Fatal(err)
	}
	seed.Providers = &ProviderState{Desired: preview.Desired, RouteGenerations: preview.RouteGenerations}
	for index := range seed.Providers.Desired.Routes {
		route := &seed.Providers.Desired.Routes[index]
		if route.TypeID == providerconfig.RouteTypeOpenAISubscriptionAppServer {
			route.Settings, err = json.Marshal(providerconfig.ProcessSettings{SchemaVersion: 1, Executable: oldExecutable})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	raw, err := json.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	db, err := ledger.Open(ctx, filepath.Join(root, "config.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `INSERT INTO configuration_revisions(revision,snapshot_json,created_at) VALUES(1,?,'fixture')`, string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO configuration_active(singleton,revision,bootstrap_file_digest) VALUES(1,1,'absent')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		authority, err := OpenAuthority(ctx, db, seed, nil)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := authority.Read(ctx)
		authority.Close()
		if err != nil || snapshot.Revision != 2 {
			t.Fatalf("cold open %d revision=%d err=%v", attempt, snapshot.Revision, err)
		}
		for _, route := range snapshot.Config.Providers.Desired.Routes {
			if route.TypeID != providerconfig.RouteTypeOpenAISubscriptionAppServer {
				continue
			}
			var settings providerconfig.ProcessSettings
			if err := json.Unmarshal(route.Settings, &settings); err != nil {
				t.Fatal(err)
			}
			if settings.Executable != "" || settings.Installation == nil || settings.Installation.Kind != providerconfig.InstallationCodexDesktop || settings.Installation.Path != filepath.Dir(filepath.Dir(oldExecutable)) {
				t.Fatalf("saved installation=%+v", settings)
			}
		}
	}
	read, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var original string
	if err := read.QueryRow(ctx, `SELECT snapshot_json FROM configuration_revisions WHERE revision=1`).Scan(&original); err != nil || original != string(raw) {
		t.Fatalf("historical revision rewritten: err=%v", err)
	}
	var receipts int
	if err := read.QueryRow(ctx, `SELECT COUNT(*) FROM configuration_actions WHERE source='native.installation-upgrade'`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("upgrade receipts=%d err=%v", receipts, err)
	}
	t.Logf("cold_opens=2 active_revision=2 upgrade_receipts=1 legacy_revision_byte_identical=true installation_root=%s old_executable_absent=true external_provider_calls=0", filepath.Dir(filepath.Dir(oldExecutable)))
}
