package palace

// crosslink_legacy_import.go — read-only adoption of a legacy `_meta.gob`'s
// databases, cross-edge rows and next cross ID, with every row classified ON
// READ through the one shared legacy edge-class classifier.
//
// Gormlin-native; nothing ported. Reference only: the earlier implementation's
// MetaDB, LoadMetaDB and edge-class backfill. None is lifted. Its
// loader adopts mailboxes, channel-health tombstones, delivery telemetry and
// dead letters from the same file; none of that is adopted here — messaging is
// not carried in v1 — and its load-time BACKFILL, which stamps a class onto the
// stored row and rewrites the file, is not ported at all: a legacy row is classified on read with NO migration file and no rewrite
// of the source.
//
// The rules this file implements, for crosslink state:
//
//   - "the existing legacy read adopts databases, cross-edge rows and the next
//     cross ID only" — the decoded shape below names exactly those three fields,
//     so a mailbox or a dead letter in the stream is dropped by the decoder
//     itself rather than by a filter someone could forget.
//   - "classifying each imported row through authority maintenance's
//     one shared legacy classifier — CreatedBy first, registry
//     second" — this file calls ClassifyLegacyRowClass in
//     edge_class_classify.go and declares no second classifier and no second
//     order. That order is load-bearing: the autolinker's `relates_to` is also a
//     registered authored relation, so registry-first would relabel
//     machine-derived rows as authored claims.
//   - "Earlier `.bin` and `.gob` snapshots carrying class-3 similarity rows are
//     handled the same way: classified on read into the EdgeClass table, with no
//     migration file and no rewrite of the source" — the numbers here
//     match the earlier table exactly (types.go), so a stored class 3 IS
//     EdgeClassSimilarity and is adopted with that meaning and counted; it is
//     never re-derived and never promoted.
//   - "A row the classifier cannot class keeps class 0, is quarantined, counted
//     and reported, stays visible, and is never promoted" — an unclassable row
//     is adopted exactly as stored, its evidence and the classifier's reason are
//     kept in the report, and nothing is dropped (the quarantine
//     report itself is authority-maintenance's audit item).
//
// The legacy file is opened read-only and is never written: the one catalog
// writer here is store.go's saveCatalogLocked, which writes `_gormlin-meta.gob`
// alone. "The earlier `_meta.gob` is never written."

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
// ChannelHealthState, DeliveryTelemetry and DeadLetterEntries cannot reach Gormlin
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
func adoptCrosslinkRowsOnRead(edges []*CrossDBEdge, storedNextID int64, report *CrosslinkImportReport) ([]*CrossDBEdge, int64, error) {
	rows := make([]*CrossDBEdge, 0, len(edges))
	highest := int64(0)
	report.Total = len(edges)
	for _, edge := range edges {
		if edge == nil {
			report.Skipped++
			continue
		}
		row, err := edge.clone()
		if err != nil {
			return nil, 0, err
		}
		if err := classifyCrossRowOnRead(row, report); err != nil {
			return nil, 0, err
		}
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
	return rows, nextID, nil
}

// classifyCrossRowOnRead decides one row's effective class and records which of
// the four outcomes it was. A recognized stored class is the stored fact and is
// never re-derived — that is what keeps a class-3 similarity row similarity
// instead of letting the classifier relabel it. Only a class-0 row is classified,
// and only by the shared classifier.
func classifyCrossRowOnRead(row *CrossDBEdge, report *CrosslinkImportReport) error {
	switch row.Class {
	case EdgeClassSemantic, EdgeClassCitation, EdgeClassSimilarity, EdgeClassSuggestion:
		report.StoredClass++
		return nil
	case EdgeClassUnclassified:
		class, ambiguity, err := ClassifyLegacyRowClass(legacyRowFromCrossEdge(row))
		if err != nil {
			return err
		}
		if ambiguity != nil {
			// Left at class 0 on purpose: a guessed class would manufacture
			// authority out of nothing and destroy the measurement of how much
			// unlabeled sludge the graph carries.
			report.Quarantined++
			report.ByReason[ambiguity.Reason]++
			report.Quarantine = append(report.Quarantine, *ambiguity)
			return nil
		}
		row.Class = class
		report.ClassifiedOnRead++
	default:
		// A stored number outside the table. The enum is open at storage
		// (the graph query contract), so the value stays exactly as stored and
		// visible; it is not a refusal and not a claim.
		report.OpenClass++
	}
	return nil
}

// adoptLegacyCrosslinks turns a decoded legacy `_meta.gob` into this Store's
// crosslink state. A legacy file carries no crosslink revision and no receipts,
// so the state starts at revision 0 with no receipts — the same empty state a
// store with no crosslink bytes has, plus the adopted rows.
func adoptLegacyCrosslinks(snap legacyCrosslinkSnapshot, path string) (*crosslinkState, CrosslinkImportReport, error) {
	report := newCrosslinkImportReport(crosslinkImportSourceLegacy, path)
	report.Databases = len(snap.Databases)
	state := newCrosslinkState()
	var err error
	state.edges, state.nextID, err = adoptCrosslinkRowsOnRead(snap.CrossEdges, snap.NextCrossID, &report)
	if err != nil {
		return nil, CrosslinkImportReport{}, err
	}
	state.rememberRawClasses(snap.CrossEdges)
	state.imported = &report
	return state, report, nil
}

// loadLegacyCatalog adopts a legacy `_meta.gob`: its databases, its cross-edge
// rows and its next cross ID, and nothing else. Mailboxes, channel health,
// delivery telemetry and dead letters are not adopted — messaging is not carried in v1 — which
// is enforced by the decoded shape itself (crosslink_legacy_import.go,
// legacyCrosslinkSnapshot), not by a filter. The file is read and closed; it is
// never written, and no migration file is produced.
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
	state, report, err := adoptLegacyCrosslinks(snap, path)
	if err != nil {
		return err
	}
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
