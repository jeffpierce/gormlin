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

func TestFileInputAndAdminEditShareOneDurableAuthority(t *testing.T) {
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
	authority, err := config.OpenAuthority(ctx, db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(seed.BootstrapConfigPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	applyFile := func(command string) seam.ConfigApplyReceipt {
		t.Helper()
		input, _, err := config.ReadBootstrapFile(root)
		if err != nil {
			t.Fatal(err)
		}
		current, err := authority.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.OpaqueID(command),
			ExpectedRevision: current.Revision, Source: "file", FileInput: &input})
		if err != nil || receipt.Outcome != "applied" {
			t.Fatalf("file action: receipt=%+v err=%v", receipt, err)
		}
		return receipt
	}
	write(`{"logging_level":"warn"}`)
	first := applyFile("file-first")
	if first.ResultingRevision == nil || *first.ResultingRevision != 2 {
		t.Fatalf("first file input used multiple revisions: %+v", first)
	}
	debug := []string{"ledger"}
	admin, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "admin-one", ExpectedRevision: 2,
		Source: "admin", Patch: seam.ConfigPatch{DebugModules: &debug}})
	if err != nil || admin.Outcome != "applied" || admin.ResultingRevision == nil || *admin.ResultingRevision != 3 {
		t.Fatalf("Admin sibling action: receipt=%+v err=%v", admin, err)
	}
	write(`{"logging_level":"warn","memory_embedding_keep_alive":"10m"}`)
	second := applyFile("file-second")
	if second.ResultingRevision == nil || *second.ResultingRevision != 4 {
		t.Fatalf("changed file input did not use one revision: %+v", second)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Config.LoggingLevel != "warn" || snapshot.Config.MemoryEmbeddingKeepAlive != "10m" ||
		len(snapshot.Config.DebugModules) != 1 || snapshot.Config.DebugModules[0] != "ledger" {
		t.Fatalf("file and Admin values diverged from one authority: logging=%q keep_alive=%q debug=%v",
			snapshot.Config.LoggingLevel, snapshot.Config.MemoryEmbeddingKeepAlive, snapshot.Config.DebugModules)
	}
}
