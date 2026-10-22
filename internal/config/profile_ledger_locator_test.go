package config_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestLocateProfileLedgerFindsDurableOnlyCustomPathReadOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	custom := filepath.Join(root, "nested", "custom-authority.db")
	want := createLocatedAuthority(t, ctx, root, custom, log)
	mainBefore := hashLocatorFile(t, custom)
	foreign := filepath.Join(root, "palace.sqlite")
	db, err := sql.Open("sqlite", foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE palace_state(value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	got, err := config.LocateProfileLedger(ctx, root, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if got.LedgerPath != custom || got.DataRoot != root || got.BootstrapConfigPath != filepath.Join(root, "gormlin.json") ||
		got.CodexHome != want.CodexHome || got.ClaudeCredentialsPath != want.ClaudeCredentialsPath {
		t.Fatalf("located config did not preserve active authority paths: got=%+v", got)
	}
	if after := hashLocatorFile(t, custom); after != mainBefore {
		t.Fatal("read-only profile discovery changed source ledger bytes")
	}
}

func TestLocateProfileLedgerAcceptsCanonicalAndReportsAmbiguity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	canonical := filepath.Join(root, "ledger", "gormlin-ledger.db")
	createLocatedAuthority(t, ctx, root, canonical, log)
	fresh, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	got, err := config.LocateProfileLedger(ctx, root, fresh)
	if err != nil || got.LedgerPath != canonical {
		t.Fatalf("canonical locator got path=%q err=%v", got.LedgerPath, err)
	}
	custom := filepath.Join(root, "secondary", "authority.db")
	createLocatedAuthority(t, ctx, root, custom, log)
	if _, err := config.LocateProfileLedger(ctx, root, fresh); err == nil || !strings.Contains(err.Error(), "More than one active Gormlin ledger") {
		t.Fatalf("ambiguous active ledgers error=%v", err)
	}
}

func TestLocateProfileLedgerPreservesConfiguredCorruptionAndCancellation(t *testing.T) {
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	seed, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(seed.LedgerPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seed.LedgerPath, []byte("corrupt configured ledger"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LocateProfileLedger(context.Background(), root, seed); err == nil || !strings.Contains(err.Error(), "configured source ledger") {
		t.Fatalf("configured corruption was not preserved: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := config.LocateProfileLedger(canceled, root, seed); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
}

func createLocatedAuthority(t *testing.T, ctx context.Context, root, path string, log *slog.Logger) config.Config {
	t.Helper()
	seed, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	seed.LedgerPath = path
	l, err := ledger.Open(ctx, path, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthority(ctx, l, seed, log)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authority.Close()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return snapshot.Config
}

func hashLocatorFile(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}
