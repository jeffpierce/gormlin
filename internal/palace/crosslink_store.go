package palace

// crosslink_store.go — the crosslink surface's durable state: additive fields
// on the product's own `_gormlin-meta.gob` (this file owns those bytes).
//
// Gormlin-native; nothing ported. Reference only: the earlier implementation's
// MetaDB, for the
// stored field set (Databases, CrossEdges, NextCrossID) and its write-to-tmp +
// rename. Nothing is lifted: that MetaDB is a second catalog file with
// mailboxes, channel health, delivery telemetry and dead letters in it, and
// none of that is adopted — messaging is out of scope here. Gormlin has one catalog file and the
// crosslink rows are fields on it.
//
// The rules this file implements for crosslink state:
// gob leaves an older file's absent fields at zero and they normalize to empty
// state at revision 0; the crosslink revision lives in this file and never on a
// database's Generation; the earlier `_meta.gob` is never written;
// and no crosslink write touches a per-database snapshot or changes any
// database Generation digest — which is exactly why the rows, the revision and
// the receipts share one flush of this one file.
//
// Every mutation clones this state, applies to the clone, flushes the file and
// only then keeps the clone: the prior in-memory state is restored on a write
// failure, so live state is never mutated before persistence.

import (
	"context"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crosslinkState is the in-memory form of the catalog file's crosslink fields.
// It is owned by the Store and is only ever replaced wholesale by a clone that
// has already been persisted.
type crosslinkState struct {
	edges    []*CrossDBEdge
	nextID   int64
	revision uint64
	// rawClasses preserves stored classes where the read view inferred another.
	// Keys are the corresponding effective row pointers in edges.
	rawClasses     map[*CrossDBEdge]EdgeClass
	legacyReceipts map[string]crosslinkMutationReceipt
	replay         map[crosslinkReplayKey]crosslinkReplayRecord
	// imported is the classify-on-read report from the adoption that produced
	// this state, or nil for a store that opened with no crosslink bytes. It is
	// NOT durable state and is deliberately absent from
	// crosslinkCatalogFields, so it can never be encoded into the catalog file:
	// no migration file is allowed, and persisting a derived report would
	// be one. crosslink_legacy_import.go owns it.
	imported *CrosslinkImportReport
}

// newCrosslinkState is the empty state a store with no crosslink bytes has:
// no rows, the first assignable provenance handle, revision 0, no receipts.
func newCrosslinkState() *crosslinkState {
	return &crosslinkState{edges: make([]*CrossDBEdge, 0), nextID: 1}
}

// adoptCrosslinkCatalog normalizes what gob decoded from the catalog file. An
// absent field decodes as zero and becomes empty state at revision 0; nothing is
// backfilled and no byte is rewritten.
//
// Every row goes through the one shared classify-on-read walk
// (crosslink_legacy_import.go), the SAME walk the legacy `_meta.gob`
// path takes. That is not redundant: a catalog file written after an earlier
// adoption still carries the class-0 rows that adoption quarantined, so reopening
// cold must class what can be classed and report what cannot, rather than
// forgetting the quarantine because the bytes are now in this product's own file. Nothing is
// written back either way, because no migration file is allowed.
//
// nextID is lifted past the largest stored ID as well as past the stored
// counter, because an ID is a provenance handle and two rows must never share
// one; a file written before the counter existed still yields unique handles.
func adoptCrosslinkCatalog(snap catalogSnapshot, path string) (*crosslinkState, CrosslinkImportReport, error) {
	report := newCrosslinkImportReport(crosslinkImportSourceCatalog, path)
	report.Databases = len(snap.Databases)
	report.Revision = snap.CrosslinkRevision
	state := newCrosslinkState()
	state.revision = snap.CrosslinkRevision
	var err error
	state.edges, state.nextID, err = adoptCrosslinkRowsOnRead(snap.CrossEdges, snap.NextCrossID, &report)
	if err != nil {
		return nil, CrosslinkImportReport{}, err
	}
	state.rememberRawClasses(snap.CrossEdges)
	state.legacyReceipts = snap.CrossReceipts
	state.replay = snap.CrosslinkReplayV2
	state.imported = &report
	return state, report, nil
}

// clone detaches the whole state, rows and receipts included, so a command can
// apply to the clone while the live state keeps answering unchanged.
func (c *crosslinkState) clone() (*crosslinkState, error) {
	if c == nil {
		return newCrosslinkState(), nil
	}
	out := &crosslinkState{edges: make([]*CrossDBEdge, 0, len(c.edges)), nextID: c.nextID,
		revision: c.revision, imported: c.imported}
	out.legacyReceipts = c.legacyReceipts
	out.replay = cloneCrosslinkReplay(c.replay)
	for _, edge := range c.edges {
		copy, err := edge.clone()
		if err != nil {
			return nil, err
		}
		out.edges = append(out.edges, copy)
		if class, ok := c.rawClasses[edge]; ok {
			if out.rawClasses == nil {
				out.rawClasses = make(map[*CrossDBEdge]EdgeClass)
			}
			out.rawClasses[copy] = class
		}
	}
	return out, nil
}

// count is the population the capacity bound reads.
func (c *crosslinkState) count() int {
	if c == nil {
		return 0
	}
	return len(c.edges)
}

// find returns the first row whose identity tuple matches, and whether one
// exists. Identity includes class, so a citation-class row never answers for an
// authored one.
func (c *crosslinkState) find(key crosslinkIdentity) (*CrossDBEdge, bool) {
	if c == nil {
		return nil, false
	}
	for _, edge := range c.edges {
		if stored, ok := edge.identity(); ok && stored == key {
			return edge, true
		}
	}
	return nil, false
}

// remove drops every row whose identity tuple matches and reports how many. No
// wildcard relation or class reaches here: the caller passes one exact tuple.
func (c *crosslinkState) remove(key crosslinkIdentity) int64 {
	if c == nil {
		return 0
	}
	kept := make([]*CrossDBEdge, 0, len(c.edges))
	removed := int64(0)
	for _, edge := range c.edges {
		if stored, ok := edge.identity(); ok && stored == key {
			removed++
			continue
		}
		kept = append(kept, edge)
	}
	if removed > 0 {
		c.edges = kept
	}
	return removed
}

// appendRow assigns the next provenance handle and appends. The caller has
// already checked the capacity bound and the identity tuple.
func (c *crosslinkState) appendRow(edge *CrossDBEdge) *CrossDBEdge {
	edge.ID = c.nextID
	c.nextID++
	c.edges = append(c.edges, edge)
	return edge
}

// nextRevision advances the crosslink revision by exactly one per applied
// command. An overflow refuses rather than wrapping a fence value.
func (c *crosslinkState) nextRevision() (uint64, error) {
	if c == nil {
		return 0, errors.New("palace: crosslink state is unavailable")
	}
	if c.revision == ^uint64(0) {
		return 0, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst,
			"The crosslink revision cannot advance safely.", "crosslink_revision_overflow")
	}
	return c.revision + 1, nil
}

// CrosslinkRowSource is what the crosslink read path needs from the byte owner:
// one detached copy of every stored row and the revision they were read at, in
// one lock hold so a page can never mix two revisions. The Store implements it;
// crosslink_query.go depends on this interface rather than on *Store, so the
// reader cannot reach a snapshot, a View or a mutation path.
type CrosslinkRowSource interface {
	CrosslinkRows(ctx context.Context) ([]CrossDBEdge, uint64, error)
	CrosslinkRevision(ctx context.Context) (uint64, error)
}

// CrosslinkRevision reads the crosslink revision alone. It exists so a
// freshness check costs one lock hold and no row copy: the set-scoped projection
// must invalidate on a crosslink write as well as on a Generation change, and
// copying up to the whole bounded population to learn one number would make the
// check more expensive than the answer.
func (s *Store) CrosslinkRevision(ctx context.Context) (uint64, error) {
	if s == nil {
		return 0, projectionUnavailable("The Palace crosslink source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.crosslinks == nil {
		return 0, nil
	}
	return s.crosslinks.revision, nil
}

// CrosslinkRows returns every stored cross row by value, deep-copied, in the
// contract's total order (source database, source ID, target database, target ID,
// relation type, class, creation time), together with the crosslink revision that
// exact set was read at. The caller owns the result: no returned row aliases live
// state, so a reader cannot mutate the catalog through a page it was handed.
func (s *Store) CrosslinkRows(ctx context.Context) ([]CrossDBEdge, uint64, error) {
	if s == nil {
		return nil, 0, projectionUnavailable("The Palace crosslink source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := s.crosslinks
	if state == nil {
		return make([]CrossDBEdge, 0), 0, nil
	}
	rows := make([]CrossDBEdge, 0, len(state.edges))
	for _, edge := range state.edges {
		if edge == nil {
			continue
		}
		row, err := edge.clone()
		if err != nil {
			return nil, 0, projectionUnavailable("The Palace crosslink metadata cannot be detached safely.", "metadata_detach_unsupported")
		}
		rows = append(rows, *row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return crosslinkRowLess(rows[i], rows[j]) })
	return rows, state.revision, nil
}

// crosslinkRowLess is the contract's page order for the query and follow
// surfaces, in the order it names the fields. Creation time is the last key and
// the assigned ID is not a key at all: an ID is a provenance handle, not an
// address, so two rows are ordered by what they ARE.
func crosslinkRowLess(left, right CrossDBEdge) bool {
	if left.SourceDB != right.SourceDB {
		return left.SourceDB < right.SourceDB
	}
	if left.SourceID != right.SourceID {
		return left.SourceID < right.SourceID
	}
	if left.TargetDB != right.TargetDB {
		return left.TargetDB < right.TargetDB
	}
	if left.TargetID != right.TargetID {
		return left.TargetID < right.TargetID
	}
	if left.RelationType != right.RelationType {
		return left.RelationType < right.RelationType
	}
	if left.Class != right.Class {
		return left.Class < right.Class
	}
	return left.CreatedAt.Before(right.CreatedAt)
}

var _ CrosslinkRowSource = (*Store)(nil)

// crosslinkStateLocked is the live state, never nil for an open Store. Callers
// hold s.mu.
func (s *Store) crosslinkStateLocked() *crosslinkState {
	if s.crosslinks == nil {
		s.crosslinks = newCrosslinkState()
	}
	return s.crosslinks
}

// commitCrosslinkStateLocked is the cloned-snapshot rule for this file: swap the
// already-applied clone in, flush the catalog file, and restore the prior state
// if the flush fails. Live state is never mutated before persistence, and a
// failed write leaves the store exactly where it was.
func (s *Store) commitCrosslinkStateLocked(candidate *crosslinkState) error {
	prior := s.crosslinks
	// An explicit crosslink mutation may persist the read classifications.
	candidate.rawClasses = nil
	s.crosslinks = candidate
	if err := s.saveCatalogLocked(); err != nil {
		s.crosslinks = prior
		return err
	}
	return nil
}
