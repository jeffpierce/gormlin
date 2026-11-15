package palace

// crosslink_legacy_import_test.go — targeted regression cover for the two
// expensive failures classify-on-read exists to prevent: a legacy row silently
// promoted to an authored claim, and a legacy file rewritten by the act of
// reading it.
//
// Gormlin-native; nothing ported. The earlier edge-class tests assert through an
// *Engine and a MetaDB write path that do not port, and its own load-time
// BACKFILL is not ported at all, so nothing is carried over:
// covered by the value-level assertions here over the exact bytes on disk and the
// report the adoption produced.
//
// Everything here runs against a fresh temporary store (the first
// fixture) whose legacy `_meta.gob` this test writes itself. Nothing reads the
// live profile.

import (
	"context"
	"encoding/gob"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// legacyMetaFixture is the shape an earlier `_meta.gob` has, INCLUDING the fields Gormlin
// must not adopt. It is declared here rather than reused from the production code
// precisely so the test proves the decoder drops them: if the production
// legacyCrosslinkSnapshot ever grew a Mailboxes field, this fixture would still
// encode one and the assertion below would still be the only thing checking.
type legacyMetaFixture struct {
	Databases   map[string]*DatabaseMeta
	CrossEdges  []*CrossDBEdge
	NextCrossID int64
	Mailboxes   map[string][]string
	NextMailID  int64
}

func writeLegacyMeta(t *testing.T, dir string, fixture legacyMetaFixture) string {
	t.Helper()
	path := filepath.Join(dir, "_meta.gob")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(file).Encode(fixture); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func legacyCrossRow(id int64, relation, createdBy string, class EdgeClass, strength float64) *CrossDBEdge {
	return &CrossDBEdge{ID: id, SourceDB: "prime", SourceID: 1, TargetDB: "vault", TargetID: 1,
		RelationType: relation, Class: class, Strength: strength,
		CreatedAt: time.Date(2026, 2, 23, 1, 2, 3, 0, time.UTC), CreatedBy: createdBy}
}

// TestLegacyCrosslinkImportClassifiesOnReadAndQuarantines is the whole of the
// classify-on-read rule in one adoption: a stored class-3 similarity row keeps its meaning, a
// class-0 row the shared classifier can class gets that class, a class-0 row it
// refuses stays at class 0 and is reported with its evidence, an unknown stored
// number stays visible with its value, and nothing about the legacy file changes.
func TestLegacyCrosslinkImportClassifiesOnReadAndQuarantines(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := writeLegacyMeta(t, dir, legacyMetaFixture{
		Databases: map[string]*DatabaseMeta{
			"prime": {Name: "prime", Description: "legacy prime"},
			"vault": {Name: "vault", Description: "legacy vault"},
		},
		CrossEdges: []*CrossDBEdge{
			// Stored class 3: the earlier similarity number, which is the same here.
			legacyCrossRow(4, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassSimilarity, 0.4),
			// Class 0 with the pre-rename autolinker tag: classifiable as similarity.
			legacyCrossRow(7, RelationRelatesTo, legacyCreatorAutoLinkPreRename, EdgeClassUnclassified, 0.5),
			// Class 0, citation mechanism on its own relation: classifiable.
			legacyCrossRow(9, RelationReferences, legacyCreatorExplicitRef, EdgeClassUnclassified, 1),
			// Class 0, unregistered relation: the classifier refuses.
			legacyCrossRow(11, "totally_made_up", "someone", EdgeClassUnclassified, 1),
			// Class 0, derived creator on the wrong relation: creator/relation conflict.
			legacyCrossRow(12, RelationSupersedes, legacyCreatorAutoLink, EdgeClassUnclassified, 1),
			// A stored number outside the table: stays visible with its value.
			legacyCrossRow(13, RelationSupersedes, "palace.graph.mutate", EdgeClass(42), 1),
		},
		NextCrossID: 5, // deliberately BEHIND the largest stored ID
		Mailboxes:   map[string][]string{"agent-1": {"queued"}},
		NextMailID:  99,
	})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	store, err := Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatalf("Open with a legacy catalog: %v", err)
	}
	defer store.Close()

	report, err := store.LegacyCrosslinkImport()
	if err != nil {
		t.Fatal(err)
	}
	if report == nil {
		t.Fatal("no crosslink import report after adopting a legacy catalog")
	}
	if report.Source != crosslinkImportSourceLegacy {
		t.Fatalf("import source = %q, want %q", report.Source, crosslinkImportSourceLegacy)
	}
	if report.Total != 6 || report.Adopted != 6 || report.Skipped != 0 {
		t.Fatalf("total/adopted/skipped = %d/%d/%d, want 6/6/0", report.Total, report.Adopted, report.Skipped)
	}
	if report.StoredClass != 1 {
		t.Fatalf("stored-class rows = %d, want 1 (the class-3 similarity row)", report.StoredClass)
	}
	if report.ClassifiedOnRead != 2 {
		t.Fatalf("classified-on-read rows = %d, want 2", report.ClassifiedOnRead)
	}
	if report.Quarantined != 2 || len(report.Quarantine) != 2 {
		t.Fatalf("quarantined = %d with %d rows, want 2 and 2", report.Quarantined, len(report.Quarantine))
	}
	if report.OpenClass != 1 {
		t.Fatalf("unknown-class rows = %d, want 1", report.OpenClass)
	}
	if report.ByReason[LegacyAmbiguousUnregisteredRelation] != 1 ||
		report.ByReason[LegacyAmbiguousCreatorRelationConflict] != 1 {
		t.Fatalf("quarantine reasons = %v, want one unregistered_relation and one creator_relation_conflict",
			report.ByReason)
	}
	// Every quarantined row keeps its exact storage coordinates, so a human can
	// find the row the classifier refused.
	for _, row := range report.Quarantine {
		if row.Row.SourceDB != "prime" || row.Row.TargetDB != "vault" || row.Detail == "" {
			t.Fatalf("quarantined row lost its evidence: %+v", row)
		}
	}
	// nextID is lifted past the largest stored handle even though the stored
	// counter was behind it: two rows must never share a provenance handle.
	if report.NextCrossID != 14 {
		t.Fatalf("next cross id = %d, want 14 (past the largest stored handle)", report.NextCrossID)
	}
	if report.Revision != 0 {
		t.Fatalf("legacy adoption revision = %d, want 0", report.Revision)
	}

	rows, revision, err := store.CrosslinkRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if revision != 0 {
		t.Fatalf("crosslink revision after adoption = %d, want 0", revision)
	}
	if len(rows) != 6 {
		t.Fatalf("adopted %d rows, want 6", len(rows))
	}
	byID := make(map[int64]CrossDBEdge, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	if got := byID[4].Class; got != EdgeClassSimilarity {
		t.Fatalf("stored class-3 row became %d, want %d (never re-derived)", got, EdgeClassSimilarity)
	}
	if got := byID[7].Class; got != EdgeClassSimilarity {
		t.Fatalf("pre-rename autolink row classified as %d, want %d", got, EdgeClassSimilarity)
	}
	if got := byID[9].Class; got != EdgeClassCitation {
		t.Fatalf("citation-mechanism row classified as %d, want %d", got, EdgeClassCitation)
	}
	if got := byID[11].Class; got != EdgeClassUnclassified {
		t.Fatalf("unregistered-relation row became %d, want 0 — a refused row is never promoted", got)
	}
	if got := byID[12].Class; got != EdgeClassUnclassified {
		t.Fatalf("creator-conflict row became %d, want 0 — a refused row is never promoted", got)
	}
	if got := byID[13].Class; got != EdgeClass(42) {
		t.Fatalf("unknown stored class became %d, want 42 — the enum is open at storage", got)
	}

	// No migration file, and the legacy file is byte-unchanged by the read.
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("the legacy _meta.gob was rewritten; classify-on-read writes nothing")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "_meta.gob", "_gormlin-meta.gob", "prime.gob", "vault.gob":
		default:
			t.Fatalf("adoption produced an unexpected file %q; there is no migration file", entry.Name())
		}
	}
}

// TestAdoptCrosslinkRowsSkipsNilSlots covers the one case gob itself refuses to
// encode: a nil slot in the stored slice, which a hand-written or partially
// migrated file can still contain in memory. It is counted as skipped, never
// adopted as a row with no identity.
func TestAdoptCrosslinkRowsSkipsNilSlots(t *testing.T) {
	report := newCrosslinkImportReport(crosslinkImportSourceLegacy, "in-memory")
	rows, nextID, err := adoptCrosslinkRowsOnRead([]*CrossDBEdge{
		nil,
		legacyCrossRow(3, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassSimilarity, 0.1),
		nil,
	}, 1, &report)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || report.Adopted != 1 || report.Skipped != 2 || report.Total != 3 {
		t.Fatalf("rows=%d report=%+v, want 1 adopted and 2 skipped of 3", len(rows), report)
	}
	if nextID != 4 {
		t.Fatalf("next cross id = %d, want 4", nextID)
	}
}
