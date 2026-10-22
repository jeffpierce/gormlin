package config_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Supports the shared immutable-revision/CAS contract with a real ledger.
// Packaged operator behavior and provider effect gating require live witnesses.
func TestDurableConfigRevisionAndRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "config.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	a, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var seen uint64
	b.SubscribeConsumer("observer", func(s config.Snapshot) error {
		seen = s.Revision
		s.Config.Bindings[0].Coordinate.VendorModelID = "local mutation"
		return nil
	})
	start := time.Now().UTC().Truncate(time.Second)
	defaultBinding := seed.Bindings[0]
	metadata, err := config.BindingMetadata(seed, defaultBinding.Coordinate)
	if err != nil {
		t.Fatal(err)
	}
	scope := seam.RequestLimitScope{AccountID: string(defaultBinding.Coordinate.AccountID), RouteInstanceID: string(defaultBinding.Coordinate.RouteInstanceID), VendorModelID: defaultBinding.Coordinate.VendorModelID, ExecutionMode: defaultBinding.Coordinate.ExecutionMode, BillingLaneID: metadata.BillingLaneID, IntendedClass: metadata.IntendedClass}
	rule := seam.RequestLimitRule{PolicyID: "policy-one", Scope: scope, Enabled: true, RequestLimit: 2, WindowStart: start, WindowEnd: start.Add(time.Hour)}
	cmd := seam.ConfigApplyCommand{CommandID: "config-one", ExpectedRevision: 1, Source: "support", Patch: seam.ConfigPatch{RequestLimit: &rule}}
	receipt, err := a.ApplyConfig(ctx, cmd)
	if err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil || *receipt.ResultingRevision != 2 {
		t.Fatalf("apply: %+v %v", receipt, err)
	}
	retry, err := a.ApplyConfig(ctx, cmd)
	if err != nil || !reflect.DeepEqual(receipt, retry) {
		t.Fatalf("retry differs: %+v %v", retry, err)
	}
	changed := cmd
	changed.Source = "different"
	if _, err = a.ApplyConfig(ctx, changed); err == nil {
		t.Fatal("changed command accepted")
	}
	stale := cmd
	stale.CommandID = "stale"
	r, err := a.ApplyConfig(ctx, stale)
	if err != nil || r.Outcome != "applied" || r.ResultingRevision == nil || *r.ResultingRevision != 3 {
		t.Fatalf("stale UI snapshot was not rebased: %+v %v", r, err)
	}
	rebasedRetry, err := a.ApplyConfig(ctx, stale)
	if err != nil || !reflect.DeepEqual(r, rebasedRetry) {
		t.Fatalf("rebased command did not replay: %+v %v", rebasedRetry, err)
	}
	snapshot, err := b.Read(ctx)
	if err != nil || snapshot.Revision != 3 || seen != 3 || snapshot.Config.RequestLimits[0].RequestLimit != 2 {
		t.Fatalf("cross-host refresh: %+v %v", snapshot, err)
	}
	if b.Current().Config.Bindings[0].Coordinate.VendorModelID == "local mutation" {
		t.Fatal("consumer mutated snapshot authority")
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old, err := config.ReadRevisionTx(ctx, tx, 1)
	if err != nil || len(old.Config.RequestLimits) != 0 {
		t.Fatalf("old revision changed: %v", err)
	}
	if err = config.CheckRevisionTx(ctx, tx, 1); err == nil {
		t.Fatal("stale admission revision accepted")
	}
	tx.Rollback()
	c, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if c.Current().Revision != 3 {
		t.Fatal("restart reset revision")
	}
	if err = os.WriteFile(filepath.Join(root, "gormlin.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = config.OpenAuthority(ctx, l, seed, nil); err != nil {
		t.Fatalf("changed bootstrap was refused instead of being applied through the authority: %v", err)
	}
}
