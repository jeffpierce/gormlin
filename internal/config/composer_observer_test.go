package config_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Observes the production durable authority with an isolated ledger. This is
// not a packaged composer/key/mouse witness.
func TestObserveComposerSettingAuthority(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	db, err := ledger.Open(ctx, filepath.Join(root, "config.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	db.UseHomes(h)
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	a, err := config.OpenAuthority(ctx, db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { a.Close() }()
	read := func(want int64, phase string) {
		t.Helper()
		view, err := a.ReadConfig(ctx)
		if err != nil || view.Composer.SendHoldMS != want {
			t.Fatalf("%s: composer=%+v err=%v", phase, view.Composer, err)
		}
		t.Logf("phase=%s revision=%d send_hold_ms=%d", phase, view.Revision, view.Composer.SendHoldMS)
	}
	apply := func(id string, settings *seam.ComposerSettings, file *seam.ConfigFileInput) {
		t.Helper()
		current, err := a.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		source := "admin"
		if file != nil {
			source = "file"
		}
		receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.OpaqueID(id),
			ExpectedRevision: current.Revision, Source: source, Patch: seam.ConfigPatch{Composer: settings}, FileInput: file})
		if err != nil || receipt.Outcome != "applied" {
			t.Fatalf("%s receipt=%+v err=%v", id, receipt, err)
		}
	}
	read(1500, "old-profile-default")
	settings := &seam.ComposerSettings{SendHoldMS: 0}
	apply("disable-local-hold", settings, nil)
	settings.SendHoldMS = 999 // The caller cannot mutate the accepted snapshot.
	read(0, "explicit-zero")
	a.Close()
	a, err = config.OpenAuthority(ctx, db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	read(0, "reopened")
	if err = os.WriteFile(seed.BootstrapConfigPath, []byte(`{"composer":{"send_hold_ms":2200}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input, _, err := config.ReadBootstrapFile(root)
	if err != nil {
		t.Fatal(err)
	}
	apply("watched-file-hold", nil, &input)
	read(2200, "watched-file")
	apply("live-hold-edit", &seam.ComposerSettings{SendHoldMS: 75}, nil)
	apply("unchanged-file-observation", nil, &input)
	read(75, "live-edit-survives-unchanged-file")
	show, collapsed := false, true
	view, err := a.ReadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "display-switches", Source: "admin",
		ExpectedRevision: view.Revision, Patch: seam.ConfigPatch{General: &seam.GeneralPatch{
			ShowThinkingByDefault: &show, BrowserSidebarCollapsedByDefault: &collapsed}}})
	if err != nil || receipt.Outcome != "applied" {
		t.Fatalf("display switch action: %+v %v", receipt, err)
	}
	a.Close()
	a, err = config.OpenAuthority(ctx, db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	view, err = a.ReadConfig(ctx)
	if err != nil || view.General.ShowThinkingByDefault || !view.General.BrowserSidebarCollapsedByDefault {
		t.Fatalf("reopened display defaults: %+v %v", view.General, err)
	}
	t.Logf("phase=display-switches-reopened revision=%d show_thinking=%t sidebar_collapsed=%t", view.Revision,
		view.General.ShowThinkingByDefault, view.General.BrowserSidebarCollapsedByDefault)
}
