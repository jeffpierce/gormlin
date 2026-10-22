package palace

// crosslink_fixture_gob_test.go — the legacy `_gormlin-meta.gob` fixture the
// crosslink import witness leg needs, plus its generator and its adoption row.
//
// W-native; no quarry provenance, and this is a deliberate finding rather than a
// preference: the quarry at db473fe6225d9a91db429be4e9971df576db17d7 ships NO
// `.gob` fixture at all. `find C:/Users/jeffr/projects/gormlin-app -iname '*.gob'`
// returns nothing, and no quarry path contains the string `_gormlin-meta` (that
// name is W's; the quarry's catalog file is `_meta.gob`, written by its
// metadb.go). So there was nothing to copy, and the fixture below is SYNTHETIC:
// generated here, from W's own `catalogSnapshot` shape in types.go:180-200, which
// is the shape `Store.loadCatalog` decodes. testdata/README.md records the same
// thing beside the bytes.
//
// What it is for. docs/claude-code-palace-2e-result-2026-09-22.md records the
// crosslink import leg as genuinely BLOCKED — "legacy `_gormlin-meta.gob` import
// — no fixture under `internal/palace/testdata` exists in this worktree" — and
// lists a "Fixture owner" item for it. A witness run needs bytes it can drop into
// a fresh data root before `Store.Open`, so the fixture is a committed FILE and
// not only an in-test encode. TestGeneratedLegacyCatalogFixtureMatchesTheCheckedInBytes
// is what keeps the two from drifting: the generator here is the only writer, and
// `go test ./internal/palace/ -run Fixture -update-palace-fixture` rewrites it.
//
// Ruling 13 is what the contents are chosen to exercise: "Quarry `.bin`/`.gob`
// with class-3 rows: classify on read into the W EdgeClass table, no migration
// file; a row that cannot be classed is quarantined and reported." The file
// therefore carries, at minimum, the two cross-edge rows the witness leg asks
// for, one of them class 3.

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// LegacyCatalogFixturePath is the committed fixture, relative to this package.
// A witness copies it to `<data root>/memory/_gormlin-meta.gob` before opening a
// store.
const LegacyCatalogFixturePath = "testdata/_gormlin-meta.gob"

// updatePalaceFixture regenerates the committed bytes instead of comparing them.
// It is a flag rather than an environment variable so the regeneration is visible
// in the command that produced the file.
var updatePalaceFixture = flag.Bool("update-palace-fixture", false,
	"rewrite internal/palace/testdata/_gormlin-meta.gob from legacyCatalogFixture()")

// The fixed instant every row in the fixture is stamped with. A generated fixture
// must be byte-reproducible, so nothing here reads the clock.
var legacyFixtureAt = time.Date(2026, 2, 23, 1, 2, 3, 0, time.UTC)

// legacyCatalogFixture is the fixture's content, in one place, so the generator
// and every assertion read the same definition.
//
// Seven rows, each present for one reason ruling 13 states:
//
//	id 4  class 3 (EdgeClassSimilarity) — THE class-3 row the witness leg requires.
//	      A recognized stored class is the stored fact and is never re-derived, so
//	      this row must still read as similarity after adoption.
//	id 7  class 0, autolinker's pre-rename creator tag — classifiable on read.
//	id 9  class 0, citation mechanism on its own relation — classifiable on read.
//	id 11 class 0, unregistered relation — the classifier refuses; quarantined at
//	      class 0, counted, reported, still visible.
//	id 12 class 0, derived creator on an authored relation — creator/relation
//	      conflict; the second quarantine reason.
//	id 13 class 42, outside the table — the enum is open at storage, so the value
//	      stays exactly as stored.
//	id 14 class 1 (EdgeClassSemantic) — a second recognized stored class, so
//	      "at least two cross-edge rows" holds even if a later ruling drops one of
//	      the class-0 cases.
//
// NextCrossID is deliberately BEHIND the largest stored id (13 < 14): adoption
// must lift the handle past every id it saw, because an id is a provenance handle
// and two rows may never share one. CrosslinkRevision is 0 and CrossReceipts is
// nil, which is what a file written before those fields existed looks like — gob
// leaves an absent field at zero.
func legacyCatalogFixture() catalogSnapshot {
	row := func(id int64, relation RelationType, createdBy string, class EdgeClass, strength float64) *CrossDBEdge {
		return &CrossDBEdge{ID: id, SourceDB: "prime", SourceID: 1, TargetDB: "vault", TargetID: 2,
			RelationType: string(relation), Class: class, Strength: strength,
			CreatedAt: legacyFixtureAt, CreatedBy: createdBy}
	}
	return catalogSnapshot{
		Databases: map[string]*DatabaseMeta{
			"prime": {Name: "prime", Description: "legacy prime", CreatedAt: legacyFixtureAt},
			"vault": {Name: "vault", Description: "legacy vault", CreatedAt: legacyFixtureAt},
		},
		DefaultDatabase: "prime",
		CrossEdges: []*CrossDBEdge{
			row(4, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassSimilarity, 0.4),
			row(7, RelationRelatesTo, legacyCreatorAutoLinkPreRename, EdgeClassUnclassified, 0.5),
			row(9, RelationReferences, legacyCreatorExplicitRef, EdgeClassUnclassified, 1),
			row(11, "totally_made_up", "someone", EdgeClassUnclassified, 1),
			row(12, RelationSupersedes, legacyCreatorAutoLink, EdgeClassUnclassified, 1),
			row(13, RelationSupersedes, "palace.graph.mutate", EdgeClass(42), 1),
			row(14, RelationSupersedes, "jeff", EdgeClassSemantic, 1),
		},
		NextCrossID: 13,
	}
}

// fixtureDigest is the exact-bytes check behind "the source is never rewritten":
// a content digest rather than a mod time, because a rewrite that produced
// identical bytes would be harmless and a rewrite with the same mod time would
// not be caught.
func fixtureDigest(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func encodeLegacyCatalogFixture(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(legacyCatalogFixture()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The generator and the guard in one test: with -update-palace-fixture it writes
// the committed file, and without it the committed file must DECODE to what the
// definition above describes. Without this row the file and the definition can
// drift and the witness would exercise bytes nothing describes.
//
// The comparison is on the decoded value, not on the bytes, and that is a fact
// about gob rather than a convenience: gob encodes a map in Go's randomized map
// iteration order, so encoding legacyCatalogFixture() twice in one process
// produces two different byte strings for the same `Databases` map. A byte
// comparison would fail at random. The decoded value is also the right claim —
// what the fixture asserts is the rows and the catalog a store adopts, not one
// serialization of them.
func TestGeneratedLegacyCatalogFixtureMatchesTheCheckedInBytes(t *testing.T) {
	want := legacyCatalogFixture()
	if *updatePalaceFixture {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		raw := encodeLegacyCatalogFixture(t)
		if err := os.WriteFile(LegacyCatalogFixturePath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote %s (%d bytes)", LegacyCatalogFixturePath, len(raw))
		return
	}
	file, err := os.Open(LegacyCatalogFixturePath)
	if err != nil {
		t.Fatalf("the committed fixture is missing; regenerate it with `go test ./internal/palace/ -run Fixture -update-palace-fixture`: %v", err)
	}
	defer file.Close()
	var got catalogSnapshot
	if err := gob.NewDecoder(file).Decode(&got); err != nil {
		t.Fatalf("the committed fixture does not decode as a catalogSnapshot: %v", err)
	}

	regenerate := "; regenerate it with `go test ./internal/palace/ -run Fixture -update-palace-fixture`"
	if got.DefaultDatabase != want.DefaultDatabase || got.NextCrossID != want.NextCrossID ||
		got.CrosslinkRevision != want.CrosslinkRevision || len(got.CrossReceipts) != 0 {
		t.Fatalf("%s header = {default %q, next %d, revision %d, receipts %d}, want {%q, %d, %d, 0}%s",
			LegacyCatalogFixturePath, got.DefaultDatabase, got.NextCrossID, got.CrosslinkRevision,
			len(got.CrossReceipts), want.DefaultDatabase, want.NextCrossID, want.CrosslinkRevision, regenerate)
	}
	if len(got.Databases) != len(want.Databases) {
		t.Fatalf("%s carries %d databases, want %d%s", LegacyCatalogFixturePath,
			len(got.Databases), len(want.Databases), regenerate)
	}
	for name, meta := range want.Databases {
		stored, ok := got.Databases[name]
		if !ok || stored == nil || stored.Name != meta.Name || stored.Description != meta.Description ||
			!stored.CreatedAt.Equal(meta.CreatedAt) {
			t.Fatalf("%s database %q = %+v, want %+v%s", LegacyCatalogFixturePath, name, stored, meta, regenerate)
		}
	}
	if len(got.CrossEdges) != len(want.CrossEdges) {
		t.Fatalf("%s carries %d cross rows, want %d%s", LegacyCatalogFixturePath,
			len(got.CrossEdges), len(want.CrossEdges), regenerate)
	}
	// Row order IS part of the fixture: adoption preserves input order, so a
	// reordered file is a different fixture even with the same rows.
	for i, row := range want.CrossEdges {
		stored := got.CrossEdges[i]
		if stored == nil || stored.ID != row.ID || stored.SourceDB != row.SourceDB || stored.SourceID != row.SourceID ||
			stored.TargetDB != row.TargetDB || stored.TargetID != row.TargetID ||
			stored.RelationType != row.RelationType || stored.Class != row.Class ||
			stored.Strength != row.Strength || stored.CreatedBy != row.CreatedBy ||
			!stored.CreatedAt.Equal(row.CreatedAt) || stored.Bidirectional != row.Bidirectional {
			t.Fatalf("%s row %d = %+v, want %+v%s", LegacyCatalogFixturePath, i, stored, row, regenerate)
		}
	}
}

// The adoption leg the 2e witness could not run, over the committed bytes rather
// than an in-test encode: what a witness will do is copy this file into a data
// root and open a store, so that is what is asserted.
func TestLegacyCatalogFixtureAdoptsWithClassifyOnRead(t *testing.T) {
	raw, err := os.ReadFile(LegacyCatalogFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "_gormlin-meta.gob"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	digestBefore := fixtureDigest(t, filepath.Join(dir, "_gormlin-meta.gob"))

	store, err := Open(t.Context(), dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	report := store.LegacyCrosslinkImport()
	if report == nil {
		t.Fatal("the store adopted the fixture without producing an import report")
	}
	if report.Source != crosslinkImportSourceCatalog {
		t.Errorf("source = %q, want %q", report.Source, crosslinkImportSourceCatalog)
	}
	if report.Databases != 2 {
		t.Errorf("databases = %d, want 2", report.Databases)
	}
	if report.Total != 7 || report.Adopted != 7 || report.Skipped != 0 {
		t.Errorf("total/adopted/skipped = %d/%d/%d, want 7/7/0", report.Total, report.Adopted, report.Skipped)
	}
	// ids 4 and 14 kept a recognized stored class; 7 and 9 were classified on
	// read; 11 and 12 were refused; 13 is outside the table.
	if report.StoredClass != 2 || report.ClassifiedOnRead != 2 || report.Quarantined != 2 || report.UnknownClass != 1 {
		t.Errorf("stored/classified/quarantined/unknown = %d/%d/%d/%d, want 2/2/2/1",
			report.StoredClass, report.ClassifiedOnRead, report.Quarantined, report.UnknownClass)
	}
	// Ruling 13's class-3 row: adopted AS similarity, never re-derived. The
	// counted name is what a receipt shows, so the count is what is asserted.
	if report.ByClass["similarity"] < 1 {
		t.Errorf("by_class = %v, want at least one similarity row (the class-3 row)", report.ByClass)
	}
	if report.ByClass["unknown"] != 1 {
		t.Errorf("by_class = %v, want the class-42 row counted as unknown", report.ByClass)
	}
	// The handle is lifted past the largest stored id (14), not left at the
	// stored counter (13), so no two rows can share a provenance handle.
	if report.NextCrossID != 15 {
		t.Errorf("next_cross_id = %d, want 15 (past the largest stored id, not the stored counter 13)", report.NextCrossID)
	}
	if report.Revision != 0 {
		t.Errorf("revision = %d, want 0: a file written before the field existed carries none", report.Revision)
	}
	if len(report.Quarantine) != 2 {
		t.Errorf("quarantine = %v, want the two refused rows with their evidence", report.Quarantine)
	}
	// Ruling 13 admits NO migration file and no rewrite of the source. Reading
	// must not have changed a byte, and no second catalog file may appear.
	if after := fixtureDigest(t, filepath.Join(dir, "_gormlin-meta.gob")); after != digestBefore {
		t.Error("opening the store rewrote _gormlin-meta.gob; ruling 13 forbids a rewrite of the source")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "_gormlin-meta.gob" {
			t.Errorf("adoption produced %q; ruling 13 admits no migration file", entry.Name())
		}
	}
}
