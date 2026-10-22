package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBindingIdentityWriterReadsRealRevisionHistory(t *testing.T) {
	ctx := context.Background()
	l := openIdentityLedger(t)
	defer l.Close()
	old := legacyBinding("account-a", "route-a", "ollama.local.proxy", "model-a")
	writeIdentitySnapshot(t, l, 1, Config{Bindings: []catalog.ModelBinding{old}}, true)
	a := NewAuthority(Config{}, nil)
	a.ledger = l

	remap := Config{Bindings: []catalog.ModelBinding{legacyBinding("account-b", "route-b", "gemini.api.generate-content", "model-b")}}
	if err := a.validateBindingIdentityHistory(ctx, remap); err == nil {
		t.Fatal("real revision history allowed a model-binding remap")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) {
			t.Fatalf("remap error = %v, want typed config refusal", err)
		}
	}
	if got := activeRevision(t, l); got != 1 {
		t.Fatalf("validation changed active revision to %d", got)
	}

	prepared := &PreparedProviderChange{authority: a, expected: 1, next: Snapshot{Revision: 2, Config: remap}}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ApplyPreparedProviderTx(ctx, tx, prepared); err == nil {
		t.Fatal("final writer allowed a remap after prepare")
	}
	_ = tx.Rollback()
	if got := activeRevision(t, l); got != 1 {
		t.Fatalf("refused writer changed active revision to %d", got)
	}

	writeIdentitySnapshot(t, l, 2, Config{}, true)
	writeIdentitySnapshot(t, l, 3, Config{Bindings: []catalog.ModelBinding{legacyBinding("account-b", "route-b", "gemini.api.generate-content", "model-b")}}, true)
	if err := a.validateBindingIdentityHistory(ctx, remap); err == nil {
		t.Fatal("remove/readd history allowed a different coordinate")
	}
}

func TestBindingIdentityPlaceholderMayReceiveInitialModel(t *testing.T) {
	ctx := context.Background()
	l := openIdentityLedger(t)
	defer l.Close()
	placeholder := Config{Bindings: []catalog.ModelBinding{legacyBinding("account-a", "route-a", "ollama.local.proxy", "")}}
	writeIdentitySnapshot(t, l, 1, placeholder, true)
	a := NewAuthority(Config{}, nil)
	a.ledger = l
	selected := Config{Bindings: []catalog.ModelBinding{legacyBinding("account-a", "route-a", "ollama.local.proxy", "model-a")}}
	if err := a.validateBindingIdentityHistory(ctx, selected); err != nil {
		t.Fatalf("initial explicit model rejected after placeholder: %v", err)
	}
	writeIdentitySnapshot(t, l, 2, selected, true)
	cleared := Config{Bindings: []catalog.ModelBinding{legacyBinding("account-a", "route-a", "ollama.local.proxy", "")}}
	if err := a.validateBindingIdentityHistory(ctx, cleared); err == nil {
		t.Fatal("unknown model erased an already-bound identity")
	}
}

func TestBindingIdentityHistoryFreezesNormalizedPayer(t *testing.T) {
	ctx := context.Background()
	l := openIdentityLedger(t)
	defer l.Close()
	writeIdentitySnapshot(t, l, 1, normalizedBinding("model-a", "lane-a"), true)
	a := NewAuthority(Config{}, nil)
	a.ledger = l
	if err := a.validateBindingIdentityHistory(ctx, normalizedBinding("model-a", "lane-b")); err == nil {
		t.Fatal("normalized history allowed a billing-lane remap with the same provider tuple")
	}
	if err := a.validateBindingIdentityHistory(ctx, normalizedBinding("model-a", "lane-a")); err != nil {
		t.Fatalf("same normalized payer rejected: %v", err)
	}
	writeIdentitySnapshot(t, l, 2, normalizedBinding("model-a", "lane-a"), true)
	if err := a.validateBindingIdentityHistory(ctx, normalizedBinding("model-a", "lane-b")); err == nil {
		t.Fatal("repeated normalized history allowed a billing-lane remap")
	}
}

func TestBindingIdentityHistoryMergesPartialLegacyCoordinates(t *testing.T) {
	ctx := context.Background()
	l := openIdentityLedger(t)
	defer l.Close()
	writeIdentitySnapshot(t, l, 1, normalizedBinding("model-a", ""), true)
	writeIdentitySnapshot(t, l, 2, normalizedBinding("", "lane-a"), true)
	a := NewAuthority(Config{}, nil)
	a.ledger = l
	if err := a.validateBindingIdentityHistory(ctx, normalizedBinding("model-a", "lane-a")); err != nil {
		t.Fatalf("complementary partial history rejected: %v", err)
	}
}

func openIdentityLedger(t *testing.T) *ledger.Ledger {
	t.Helper()
	l, err := ledger.Open(context.Background(), filepath.Join(t.TempDir(), "identity.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE configuration_revisions (revision INTEGER PRIMARY KEY CHECK(revision>0), snapshot_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE configuration_active (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL REFERENCES configuration_revisions(revision), bootstrap_file_digest TEXT NOT NULL)`,
	} {
		if _, err := tx.Exec(context.Background(), stmt); err != nil {
			tx.Rollback()
			l.Close()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		l.Close()
		t.Fatal(err)
	}
	return l
}

func writeIdentitySnapshot(t *testing.T, l *ledger.Ledger, revision uint64, c Config, active bool) {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(context.Background(), `INSERT INTO configuration_revisions(revision,snapshot_json,created_at) VALUES(?,?,?)`, revision, string(raw), "2026-09-20T00:00:00Z"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if active {
		if _, err = tx.Exec(context.Background(), `INSERT INTO configuration_active(singleton,revision,bootstrap_file_digest) VALUES(1,?,?) ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision`, revision, "test"); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func activeRevision(t *testing.T, l *ledger.Ledger) uint64 {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var revision uint64
	if err := tx.QueryRow(context.Background(), `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func legacyBinding(account, route, routeType, model string) catalog.ModelBinding {
	return catalog.ModelBinding{Coordinate: seam.BindingCoordinate{
		ModelBindingID: "binding-1", AccountID: seam.OpaqueID(account), RouteInstanceID: seam.OpaqueID(route),
		RouteTypeID: seam.OpaqueID(routeType), VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary, RouteGeneration: 1,
	}}
}

func normalizedBinding(model, lane string) Config {
	return Config{Providers: &ProviderState{Desired: providerconfig.Desired{
		Routes:   []providerconfig.Route{{ID: "route-a", AccountID: "account-a", TypeID: "ollama.local.proxy"}},
		Bindings: []providerconfig.Binding{{ID: "binding-1", RouteID: "route-a", VendorModelID: model, Mode: seam.ExecutionModeOrdinary, BillingLaneID: lane}},
	}}}
}

var _ interface {
	QueryRow(context.Context, string, ...any) *sql.Row
} = (*ledger.ReadTx)(nil)
