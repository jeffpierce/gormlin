// Command gormlin-import moves one machine's existing Gormlin history out of
// the old SQLite ledger into the plain files the app now uses
// (docs/sqlite-removal-design-2026-10-27.md, Jeff 2026-10-27: "One-shot
// importer"). It only reads the ledger and never changes it. The Gormlin app
// itself links no SQLite; this command is the only place that does.
//
// Usage: gormlin-import --data-root <folder> [--ledger <file>]
//
// Each domain registers one step (see steps.go). A step reads its old rows
// and writes them through its own package's store, writing each target file
// from scratch, so running the import again replaces its output instead of
// duplicating it.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	_ "modernc.org/sqlite"
)

func main() {
	dataRoot := flag.String("data-root", "", "the Gormlin data root to import into (required)")
	ledgerPath := flag.String("ledger", "", "the old ledger file (default <data-root>/ledger/gormlin-ledger.db)")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(context.Background(), *dataRoot, *ledgerPath, log); err != nil {
		log.Error("import stopped", "module", "import", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, dataRoot, ledgerPath string, log *slog.Logger) error {
	if dataRoot == "" {
		return fmt.Errorf("--data-root is required")
	}
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		return err
	}
	if ledgerPath == "" {
		ledgerPath = filepath.Join(root, "ledger", "gormlin-ledger.db")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(ledgerPath)+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open ledger %s: %w", ledgerPath, err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("open ledger %s: %w", ledgerPath, err)
	}
	store, err := filestore.New(root, log)
	if err != nil {
		return err
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].order < steps[j].order })
	log.Info("import started", "module", "import", "ledger", ledgerPath, "data_root", root, "steps", len(steps))
	for _, s := range steps {
		started := time.Now()
		count, err := s.run(ctx, db, store, log)
		if err != nil {
			return fmt.Errorf("step %s: %w", s.name, err)
		}
		log.Info("import step done", "module", "import", "step", s.name, "records", count, "duration_ms", time.Since(started).Milliseconds())
	}
	log.Info("import finished", "module", "import", "steps", len(steps))
	return nil
}
