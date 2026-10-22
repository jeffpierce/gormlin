// ported from gormlin-app internal/palace/citation_contract.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergences (contracts/catalog/palace-citations.v1.md, "State ownership" and
// "Wire shape"; contracts/catalog/palace-port-manifest.v1.md §5):
//   - CitationIndex drops its revision map: SetForward no longer takes a
//     revision and never returns ErrStaleCitationRevision, because it is a
//     build-time insert inside one whole-view rebuild rather than an
//     incremental live update raced against out-of-order writes.
//   - CitationDelta and CitationWriteHook do not port: the Store never
//     notifies a projection (palace-projection-seam.v1.md), so nothing
//     computes or consumes an incremental delta.
//   - CitationRebuildReport, CitationRebuildMode and its Phantom field do not
//     port: a whole-view rebuild cannot produce a phantom source (no memory
//     can be missing from a View that was just built from it), and there is
//     exactly one rebuild mode — the quarry's dry run — because the projection
//     never writes.
//   - CitationDrift.Quarantined changes from []CitationPosting to the typed
//     CitationQuarantineStatus, reporting "not-observed" until the
//     authority-maintenance owner's classifier quarantine report exists
//     (ruling 36); it is never a bare zero, which would assert a clean audit
//     nobody ran.
//   - CitationDrift gains StoredUnavailable so a source without the existing
//     crosslink row reader can report that limitation without fabricating an
//     empty Missing/Extra pair. The live Store provides that reader; read
//     failures propagate as errors instead of becoming an assumed-empty set.
package palace

import "sync"

// ProjectionName is the citations projection's registered name, used in
// diagnostics and by ProjectionFootprint.
const citationsProjectionName = "citations"

// CitationPosting is one desired citation: Source cites Target. Source and
// Target may be in different databases.
type CitationPosting struct {
	Source MemoryRef
	Target MemoryRef
}

// CitationIndex is the ViewSet-scoped projection of desired postings, built
// fresh by one RebuildSet call.
//
//	forward:   source -> the refs its text cites (deduped, first-seen order
//	           preserved by the slice; self-references excluded)
//	backlinks: target -> the sources citing it (maintained as the exact
//	           inverse of forward by SetForward; never written directly)
//	archived:  sources currently archived (Memory.IsArchived); postings are
//	           RETAINED, queries exclude them unless asked
//
// mu guards every map. Readers take RLock; SetForward/SetArchived take Lock.
// No method here ever acquires a Store lock or holds a View past the rebuild
// that read it.
type CitationIndex struct {
	mu        sync.RWMutex
	forward   map[MemoryRef][]MemoryRef
	backlinks map[MemoryRef][]MemoryRef
	archived  map[MemoryRef]bool
}

// newCitationIndex returns an empty index.
func newCitationIndex() *CitationIndex {
	return &CitationIndex{
		forward:   make(map[MemoryRef][]MemoryRef),
		backlinks: make(map[MemoryRef][]MemoryRef),
		archived:  make(map[MemoryRef]bool),
	}
}

// ResolvedRefs is the parser-resolution result for one memory: what its text
// cites, split by whether the target exists right now (within the caller's
// scope; a reference to a catalogued database outside scope is neither
// Resolved nor Dangling — see citation_rebuild.go's out-of-scope split).
type ResolvedRefs struct {
	Source   MemoryRef
	Resolved []MemoryRef // target exists in the named, in-scope database
	Dangling []MemoryRef // well-formed, names a known database, target absent
	SelfRefs int         // references to Source itself, excluded
}

// CitationQuarantineStatus is the typed value CitationDrift.Quarantined and
// CitationStats.Quarantined report (ruling 36): a count would silently read
// as zero, asserting an audit that never ran.
type CitationQuarantineStatus string

const (
	// CitationQuarantineNotObserved is the only value v1 ever reports: no W
	// subsystem observes citation-class quarantine yet (that report is a
	// maintenance-audit item owned by palace-authority-maintenance.v1.md,
	// later).
	CitationQuarantineNotObserved CitationQuarantineStatus = "not-observed"
)

// ResolveTotals carries the resolver counters from one rebuild pass. Stats
// copies these values into the maintenance summary while calculating the
// posting counts from the index itself.
type ResolveTotals struct {
	Dangling, OutOfScope, SelfRefsSkipped int
}

// CitationStats is the maintenance-facing summary.
type CitationStats struct {
	Sources         int // memories with at least one posting
	Targets         int // memories cited at least once
	Postings        int // total forward postings
	CrossDB         int // postings whose Source.Database != Target.Database
	Dangling        int // postings whose target does not exist, in scope
	OutOfScope      int // postings naming a catalogued database outside scope
	SelfRefsSkipped int // self-references excluded during the last rebuild
	ArchivedSources int // sources currently archived
	Quarantined     CitationQuarantineStatus
}

// CitationQueryOptions governs the read API.
type CitationQueryOptions struct {
	IncludeArchived bool // include postings whose SOURCE is archived
	Limit           int  // 0 = no limit
}

// CitationDrift is one desired-versus-stored reconciliation result. Database
// is the database name for a local reconciliation and "" for cross-database.
// Applied is always false: this projection never writes, so a repair is a
// separate, byte-owning contract (palace-authority-maintenance.v1.md, v1.1).
type CitationDrift struct {
	Database    string
	Missing     []CitationPosting // desired, not stored
	Extra       []CitationPosting // stored as a citation, not desired
	Quarantined CitationQuarantineStatus
	Applied     bool
	// StoredUnavailable is true only when the source does not expose the
	// crosslink row reader. It prevents an absent capability from looking like
	// an empty stored set; read errors from an available reader are returned.
	StoredUnavailable bool
}

// Drifted reports whether a repair would change anything. A cross drift whose
// stored side is unavailable is never "drifted": there is nothing to compare.
func (d CitationDrift) Drifted() bool {
	if d.StoredUnavailable {
		return false
	}
	return len(d.Missing) > 0 || len(d.Extra) > 0
}
