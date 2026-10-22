# internal/palace/testdata

Provenance for every byte in this directory. Written under
`contracts/catalog/palace-port-manifest.v1.md`'s provenance-header rule, which
applies to a generated fixture as much as to a ported source file: a reader must
be able to tell where the bytes came from without running anything.

## `_gormlin-meta.gob`

- **Status: SYNTHETIC.** Not copied from the quarry.
- **Why synthetic.** The quarry at
  `db473fe6225d9a91db429be4e9971df576db17d7`
  (`C:/Users/jeffr/projects/gormlin-app`) ships no `.gob` fixture of any kind —
  `find … -iname '*.gob'` returns nothing — and no quarry file mentions
  `_gormlin-meta` at all. That name is W's: the quarry's catalog file is
  `_meta.gob`, written by quarry `internal/palace/metadb.go`. So there was
  nothing to copy with provenance, and the fixture is generated instead.
- **Generator.** `internal/palace/crosslink_fixture_gob_test.go`,
  `legacyCatalogFixture()`. It is the only writer of this file. Regenerate with:

      go test ./internal/palace/ -run Fixture -update-palace-fixture

  `TestGeneratedLegacyCatalogFixtureMatchesTheCheckedInBytes` fails if the
  committed bytes and that definition ever disagree, so the file cannot drift
  away from its description.
- **Shape.** W's own `catalogSnapshot` (`internal/palace/types.go:180-200`), gob
  encoded — the exact shape `Store.loadCatalog` (`internal/palace/store.go:78`)
  decodes. Written as a *legacy* file: `CrosslinkRevision` is 0 and
  `CrossReceipts` is absent, which is what a catalog written before those
  additive fields existed looks like (rulings 21 and 43).
- **Contents.** Two catalogued databases (`prime`, `vault`, default `prime`) and
  seven cross-edge rows. One row is **class 3** (`EdgeClassSimilarity`, id 4),
  which is what the crosslink import witness leg requires; a second recognized
  stored class is id 14 (class 1). Two rows are class 0 and classifiable on read
  (ids 7, 9), two are class 0 and unclassable so they quarantine (ids 11, 12),
  and one carries the out-of-table value 42 (id 13). `NextCrossID` is 13, behind
  the largest stored id, so adoption must lift the handle to 15.
- **What it is for.** `docs/claude-code-palace-2e-result-2026-09-22.md` records
  the legacy `_gormlin-meta.gob` import leg as genuinely blocked — "no fixture
  under `internal/palace/testdata` exists in this worktree" — and lists a
  "Fixture owner" item for it. A witness copies this file into a fresh data
  root's memory directory as `_gormlin-meta.gob` and then opens the store; the
  adoption report is the observable (`Store.LegacyCrosslinkImport`, and the
  `palace.crosslink` import diagnostic).
- **No live data.** Every row is invented, every timestamp is the fixed instant
  `2026-02-23T01:02:03Z`, and nothing here was read from Jeff's profile or from
  any running store.
