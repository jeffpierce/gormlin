package palace

// crosslink_legacy_import.go — read-only adoption of a legacy `_meta.gob`'s
// databases, cross-edge rows and next cross ID, with every row classified ON
// READ through the one shared legacy edge-class classifier
// (contracts/catalog/palace-port-manifest.v1.md row 300, owns_bytes yes).
//
// W-native; no quarry provenance. Reference only:
// internal/palace/metadb.go (MetaDB, LoadMetaDB) and
// internal/palace/edge_class_backfill.go @
// db473fe6225d9a91db429be4e9971df576db17d7. Neither is lifted. The quarry's
// loader adopts mailboxes, channel-health tombstones, delivery telemetry and
// dead letters from the same file; none of that is adopted here — messaging is
// E03 — and the quarry's load-time BACKFILL, which stamps a class onto the
// stored row and rewrites the file, is not ported at all: ruling 13 is explicit
// that a legacy row is classified on read with NO migration file and no rewrite
// of the source.
//
// The rules this file implements, from palace-crosslink.v1.md "Crosslink state":
//
//   - "the existing legacy read adopts databases, cross-edge rows and the next
//     cross ID only" — the decoded shape below names exactly those three fields,
//     so a mailbox or a dead letter in the stream is dropped by the decoder
//     itself rather than by a filter someone could forget.
//   - "classifying each imported row through palace-authority-maintenance.v1.md's
//     one shared legacy classifier (ruling 44) — CreatedBy first, registry
//     second" — this file calls ClassifyLegacyRowClass in
//     edge_class_classify.go and declares no second classifier and no second
//     order. That order is load-bearing: the autolinker's `relates_to` is also a
//     registered authored relation, so registry-first would relabel
//     machine-derived rows as authored claims.
//   - "Quarry `.bin` and `.gob` snapshots carrying class-3 similarity rows are
//     handled the same way: classified on read into the EdgeClass table, with no
//     migration file and no rewrite of the source (ruling 13)" — W's numbers
//     match the quarry's table exactly (types.go), so a stored class 3 IS
//     EdgeClassSimilarity and is adopted with that meaning and counted; it is
//     never re-derived and never promoted.
//   - "A row the classifier cannot class keeps class 0, is quarantined, counted
//     and reported, stays visible, and is never promoted" — an unclassable row
//     is adopted exactly as stored, its evidence and the classifier's reason are
//     kept in the report, and nothing is dropped (ruling 36; the quarantine
//     report itself is authority-maintenance's audit item).
//
// The legacy file is opened read-only and is never written: W's one catalog
// writer is store.go's saveCatalogLocked, which writes `_gormlin-meta.gob`
// alone. "The quarry's `_meta.gob` is never written."

import (
	"encoding/gob"
	"errors"
	"io"
	"os"
	"time"
)

// Where a crosslink import read its rows from. Both paths run the same
// classify-on-read, because a `_gormlin-meta.gob` written after an earlier
// adoption still holds the class-0 rows that adoption quarantined, and reopening
// cold must report them again rather than forget them.
const (
	crosslinkImportSourceLegacy  = "legacy-meta-gob"
	crosslinkImportSourceCatalog = "gormlin-meta-gob"
)

// legacyCrosslinkSnapshot is the ONLY shape a legacy `_meta.gob` is decoded
// into. gob matches struct fields by name and ignores stream fields the receiver
// does not declare, so naming exactly these three is what enforces "databases,
// cross-edge rows and the next cross ID only": mailboxes, NextMailID,
// ChannelHealthState, DeliveryTelemetry and DeadLetterEntries cannot reach W
// even by accident.
type legacyCrosslinkSnapshot struct {
	Databases   map[string]*DatabaseMeta
	CrossEdges  []*CrossDBEdge
	NextCrossID int64
}

// legacyRowFromCrossEdge flattens one stored cross row into the shared
// classifier's vocabulary. Unlike LegacyRowFromEdge, the two endpoints carry
// their own database names, because a cross row records them.
func legacyRowFromCrossEdge(edge *CrossDBEdge) LegacyGraphRow {
	return LegacyGraphRow{
		SourceDB: edge.SourceDB, TargetDB: edge.TargetDB,
		SourceID: edge.SourceID, TargetID: edge.TargetID,
		RelationType: edge.RelationType, Strength: edge.Strength,
		CreatedAt: edge.CreatedAt, CreatedBy: edge.CreatedBy,
		Bidirectional: edge.Bidirectional, Metadata: edge.Metadata,
	}
}

// adoptCrosslinkRowsOnRead is the one classify-on-read walk both adoption paths
// take. It clones every row (the caller's decoded slice is never retained),
// assigns a class to a class-0 row the shared classifier can class, leaves a row
// it cannot class at class 0 with its evidence in the report, and lifts nextID
// past every handle it saw so two rows can never share one.
//
// Nothing here writes: the returned rows are in-memory state for this Store, the
// file that was read is closed untouched, and no migration file is produced.
func adoptCrosslinkRowsOnRead(edges []*CrossDBEdge, storedNextID int64, report *CrosslinkImportReport) ([]*CrossDBEdge, int64) {
	rows := make([]*CrossDBEdge, 0, len(edges))
	highest := int64(0)
	report.Total = len(edges)
	for _, edge := range edges {
		if edge == nil {
			report.Skipped++
			continue
		}
		row := edge.clone()
		classifyCrossRowOnRead(row, report)
		rows = append(rows, row)
		report.Adopted++
		report.ByClass[graphClassName(row.Class)]++
		if row.ID > highest {
			highest = row.ID
		}
	}
	nextID := storedNextID
	if nextID <= highest {
		nextID = highest + 1
	}
	if nextID < 1 {
		nextID = 1
	}
	report.NextCrossID = nextID
	return rows, nextID
}

// classifyCrossRowOnRead decides one row's effective class and records which of
// the four outcomes it was. A recognized stored class is the stored fact and is
// never re-derived — that is what keeps a class-3 similarity row similarity
// instead of letting the classifier relabel it. Only a class-0 row is classified,
// and only by the shared classifier.
func classifyCrossRowOnRead(row *CrossDBEdge, report *CrosslinkImportReport) {
	switch row.Class {
	case EdgeClassSemantic, EdgeClassCitation, EdgeClassSimilarity, EdgeClassSuggestion:
		report.StoredClass++
		return
	case EdgeClassUnclassified:
		class, ambiguity := ClassifyLegacyRowClass(legacyRowFromCrossEdge(row))
		if ambiguity != nil {
			// Left at class 0 on purpose: a guessed class would manufacture
			// authority out of nothing and destroy the measurement of how much
			// unlabeled sludge the graph carries.
			report.Quarantined++
			report.ByReason[ambiguity.Reason]++
			report.Quarantine = append(report.Quarantine, *ambiguity)
			return
		}
		row.Class = class
		report.ClassifiedOnRead++
	default:
		// A stored number outside the table. The enum is open at storage
		// (palace-graph-query.v1.md), so the value stays exactly as stored and
		// visible; it is not a refusal and not a claim.
		report.UnknownClass++
	}
}

// adoptLegacyCrosslinks turns a decoded legacy `_meta.gob` into this Store's
// crosslink state. A legacy file carries no crosslink revision and no receipts,
// so the state starts at revision 0 with no receipts — the same empty state a
// store with no crosslink bytes has, plus the adopted rows.
func adoptLegacyCrosslinks(snap legacyCrosslinkSnapshot, path string) (*crosslinkState, CrosslinkImportReport) {
	report := newCrosslinkImportReport(crosslinkImportSourceLegacy, path)
	report.Databases = len(snap.Databases)
	state := newCrosslinkState()
	state.edges, state.nextID = adoptCrosslinkRowsOnRead(snap.CrossEdges, snap.NextCrossID, &report)
	state.imported = &report
	return state, report
}

// loadLegacyCatalog adopts a legacy `_meta.gob`: its databases, its cross-edge
// rows and its next cross ID, and nothing else. Mailboxes, channel health,
// delivery telemetry and dead letters are not adopted — messaging is E03 — which
// is enforced by the decoded shape itself (crosslink_legacy_import.go,
// legacyCrosslinkSnapshot), not by a filter. The file is read and closed; it is
// never written, and no migration file is produced (rulings 13, 21, 43).
func (s *Store) loadLegacyCatalog(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	started := time.Now()
	snap, err := decodeLegacyCrosslinkSnapshot(f)
	if err != nil {
		return err
	}
	for name, meta := range snap.Databases {
		if !validName(name) || meta == nil {
			return errors.New("palace: invalid database catalog entry")
		}
		s.catalog[name] = meta
	}
	state, report := adoptLegacyCrosslinks(snap, path)
	s.crosslinks = state
	crosslinkImportDiagnostic(s.log, report, started)
	return nil
}

// decodeLegacyCrosslinkSnapshot reads the legacy file into the three-field shape
// above. The reader is the caller's already-open handle, so this function opens
// and closes nothing and cannot be the thing that writes.
func decodeLegacyCrosslinkSnapshot(r io.Reader) (legacyCrosslinkSnapshot, error) {
	var snap legacyCrosslinkSnapshot
	if err := gob.NewDecoder(r).Decode(&snap); err != nil {
		return legacyCrosslinkSnapshot{}, err
	}
	return snap, nil
}
