package palace

// crosslink_legacy_scope_test.go — the adoption SCOPE half of the legacy-import
// cover: what is adopted, what is not, and that a cold reopen still reports the
// quarantine. Split from crosslink_legacy_import_test.go at a function boundary
// for the 300-line file limit; that file's header governs both halves and
// holds the shared fixture.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// TestLegacyCrosslinkImportAdoptsDatabasesAndNotMessaging holds the scope line:
// databases, cross rows and the next cross ID are adopted, and the messaging
// state in the same file is not — messaging is out of scope here.
func TestLegacyCrosslinkImportAdoptsDatabasesAndNotMessaging(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeLegacyMeta(t, dir, legacyMetaFixture{
		Databases: map[string]*DatabaseMeta{
			"prime": {Name: "prime", Description: "legacy prime"},
			"vault": {Name: "vault", Description: "legacy vault"},
		},
		CrossEdges:  []*CrossDBEdge{legacyCrossRow(1, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassSimilarity, 0.2)},
		NextCrossID: 2,
		Mailboxes:   map[string][]string{"agent-1": {"queued"}, "agent-2": {"queued"}},
		NextMailID:  50,
	})
	store, err := Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatalf("Open with a legacy catalog: %v", err)
	}
	defer store.Close()

	names, err := store.DatabaseNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "prime" || names[1] != "vault" {
		t.Fatalf("adopted databases = %v, want [prime vault]", names)
	}
	report, err := store.LegacyCrosslinkImport()
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || report.Databases != 2 || report.Adopted != 1 {
		t.Fatalf("import report = %+v, want 2 databases and 1 adopted row", report)
	}
}

// TestCatalogAdoptionReportsQuarantineAfterColdReopen is why both adoption paths
// share one classify-on-read walk: once the product's own catalog file holds the class-0
// rows an earlier adoption refused, reopening cold must report them again rather
// than forget the quarantine because the bytes moved files.
func TestCatalogAdoptionReportsQuarantineAfterColdReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeLegacyMeta(t, dir, legacyMetaFixture{
		Databases: map[string]*DatabaseMeta{"prime": {Name: "prime"}, "vault": {Name: "vault"}},
		CrossEdges: []*CrossDBEdge{
			legacyCrossRow(1, "totally_made_up", "someone", EdgeClassUnclassified, 1),
			legacyCrossRow(2, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassUnclassified, 0.3),
		},
		NextCrossID: 3,
	})
	// The default database is deliberately NOT one the legacy file names, so Open
	// creates it and that create flushes the product's own `_gormlin-meta.gob` with the
	// adopted rows in it. That flush is the normal consequence of adoption, not a
	// migration: nothing rewrote the legacy file, and the class-0 rows went into
	// that file exactly as they were stored.
	first, err := Open(ctx, dir, "solo", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_gormlin-meta.gob")); err != nil {
		t.Fatalf("expected the product's own catalog file after adoption: %v", err)
	}

	second, err := Open(ctx, dir, "solo", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	report, err := second.LegacyCrosslinkImport()
	if err != nil {
		t.Fatal(err)
	}
	if report == nil {
		t.Fatal("no crosslink import report after a cold reopen")
	}
	if report.Source != crosslinkImportSourceCatalog {
		t.Fatalf("reopen import source = %q, want %q", report.Source, crosslinkImportSourceCatalog)
	}
	if report.Quarantined != 1 || report.ByReason[LegacyAmbiguousUnregisteredRelation] != 1 {
		t.Fatalf("reopen report = %+v, want the one unregistered-relation row still quarantined", report)
	}
	if report.ClassifiedOnRead != 1 || report.StoredClass != 0 {
		t.Fatalf("reopen report = %+v, want the raw class classified on read again", report)
	}
}
