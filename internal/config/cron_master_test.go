package config

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCronMasterDefaultsAndLegacySnapshotReadback(t *testing.T) {
	fresh := Defaults()
	if fresh.CronEnabled == nil || *fresh.CronEnabled || fresh.CronSchedulerEnabled() {
		t.Fatalf("new profile cron default = %+v, want explicitly disabled", fresh.CronEnabled)
	}

	legacy := fresh
	legacy.CronEnabled = nil
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	read, err := validateSnapshot(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if read.CronEnabled != nil || !read.CronSchedulerEnabled() || !generalSettings(read).CronEnabled {
		t.Fatalf("legacy missing master field did not preserve old scheduler behavior: field=%v view=%+v", read.CronEnabled, generalSettings(read))
	}

	explicit := false
	legacy.CronEnabled = &explicit
	read, err = validateSnapshot(legacy)
	if err != nil || read.CronEnabled == nil || *read.CronEnabled || read.CronSchedulerEnabled() {
		t.Fatalf("explicitly paused snapshot changed: config=%+v err=%v", read.CronEnabled, err)
	}
}

func TestCronMasterGeneralPatchPersistsAndReadsBack(t *testing.T) {
	cfg := Defaults()
	enabled := true
	updated, err := applyPatch(cfg, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{
		General: &seam.GeneralPatch{CronEnabled: &enabled},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.CronEnabled == nil || !*updated.CronEnabled || !generalSettings(updated).CronEnabled {
		t.Fatalf("enabled master did not read back: config=%+v general=%+v", updated.CronEnabled, generalSettings(updated))
	}
	if updated.CronEnabled == cfg.CronEnabled {
		t.Fatal("the live patch retained the caller's mutable bool pointer")
	}
}

func TestCronMasterBootstrapFieldAcceptsExplicitEnable(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), []byte(`{"cron_enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, sources, err := Seed(Flags{DataRoot: root}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CronSchedulerEnabled() || cfg.CronEnabled == nil || !*cfg.CronEnabled {
		t.Fatalf("bootstrap cron_enabled was not applied: %+v", cfg.CronEnabled)
	}
	for _, source := range sources {
		if source.Field == "CronEnabled" {
			if source.From != "file" || source.Value != "true" {
				t.Fatalf("CronEnabled census = %+v, want explicit file value", source)
			}
			return
		}
	}
	t.Fatal("bootstrap source census omitted the explicit cron master setting")
}
