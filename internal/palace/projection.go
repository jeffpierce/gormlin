package palace

// projection.go — the read view a Palace projection gets from the Store.
//
// W-native file. It is not ported from the quarry and carries no quarry
// provenance header; the algorithms that port onto this seam carry theirs.
// contracts/catalog/palace-projection-seam.v1.md is the authoritative
// definition of every rule named here. This file declares the shapes only: the
// Store's methods that satisfy ProjectionSource are written by the Store owner
// in projection_source.go and projection_view.go, never by a projection leaf.
// The 2026-09-21 amendments are the prime's seam rulings 1-8, cited inline.
//
// The one invariant everything below rests on: a published Palace snapshot is
// immutable. Every Store mutation path clones the snapshot, persists the
// clone, and swaps the pointer, so the state a View was handed can never be
// rewritten underneath it. That is why a View is safe to read with no lock
// held, and why nothing here needs a callback that runs under the Store's
// mutex.
//
// Three rules cover the whole seam. A projection never writes: it has no
// mutation path, and a derived conclusion is never persisted as authority. A
// projection never holds bytes past a generation: everything a View yields is
// borrowed, and a projection copies what it keeps. A projection never nests
// locks with the Store: acquire a View (the Store takes and releases its own
// mutex inside the call), compute with no lock held, then take the
// projection's own lock only to publish the finished result.
//
// These types are Palace-internal. No module outside internal/palace may
// accept, hold, or be handed a View, a ViewSet, or a Generation; ADR-0002
// forbids non-Palace modules reading Palace snapshots or in-memory structures.
// Projections expose their conclusions through internal/seam wire types.
// Scoped bootstrap obeys the same rule: it reports per-role provenance through
// internal/seam as {database, digest, sequence}, never a View — ruling 8.

import "context"

// Generation names one immutable published state of one Palace database. It is
// the only freshness key a projection may use.
//
// Digest is the identity: two Generations describe the same bytes exactly when
// their Database and Digest match. Sequence orders them and never decreases
// for a database within a Store's lifetime; it is an ordering aid, not an
// identity. GraphRevision is the snapshot's own graph-topology revision,
// carried so that a projection reading nothing but edge rows may treat an
// unchanged GraphRevision as fresh even across a Digest change. Any projection
// that also reads a memory field or a vector keys on Digest.
//
// Nothing here carries a crosslink revision — ruling 6. A cross-database
// conclusion carries its whole Generation set, plus the crosslink file's own
// revision once that contract lands.
type Generation struct {
	Database      string
	Sequence      uint64
	Digest        string
	GraphRevision uint64
}

// VectorCohort is the exact embedding cohort a vector scan is confined to. It
// mirrors the compatibility gate the semantic surfaces already apply: model,
// input scheme, model digest and dimension must all match, so vectors from a
// superseded model are never scored against a current query.
//
// A cohort is supplied by the caller from its pinned embedding profile. A View
// does not invent one: configuration is not snapshot state.
type VectorCohort struct {
	Model       string
	InputScheme string
	ModelDigest string
	Dimensions  int
}

// VectorCohortStat reports how many stored vectors fall in one cohort, so
// staleness and index-coverage projections share one count instead of each
// scanning for its own.
type VectorCohortStat struct {
	Cohort   VectorCohort
	Memories int
	Archived int
}

// BuiltUnder is the non-snapshot input a projection's published state was
// built under — ruling 4. A Generation names the bytes; this names the
// configuration they were read with: the cohort a dense arm scanned and the
// config revision its knobs came from. A projection compares it on every
// served read, and a cohort or config change is a discard and a rebuild, never
// a stale-as-ready: that state was computed under inputs that no longer exist.
type BuiltUnder struct {
	Cohort         VectorCohort
	ConfigRevision uint64
}

// MemoryReader is the memory half of a View.
// Every Memory is returned by value and every slice reachable from it is
// borrowed from the published snapshot: read it, never write to it, and copy
// anything retained past Release. Iteration is in ascending ID order so that
// two rebuilds over the same Generation produce identical derived state; a
// projection must never depend on map order and must never expose one.
//
// Archived records are included. Filtering archived rows is each projection's
// own decision, stated in its own contract, because an audit wants the rows a
// recall arm wants hidden.
type MemoryReader interface {
	MemoryCount() int
	MemoryIDs() []int64
	Memory(id int64) (Memory, bool)
	EachMemory(ctx context.Context, fn func(memory Memory) bool) error
}

// EdgeReader is the edge half of a View. OutEdges and InEdges answer from the
// snapshot's own directed indexes and return the stored rows for that
// endpoint; a bidirectional link is two stored rows and appears as two.
// EachEdge walks the outgoing index only, so it yields each logical row once.
// Order is deterministic: ascending source ID, then target, relation type,
// class, creation time and strength, matching the graph query page order.
// Edge.Metadata is borrowed under the same read-only rule as memory slices.
type EdgeReader interface {
	EdgeCount() int
	OutEdges(id int64) []Edge
	InEdges(id int64) []Edge
	EachEdge(ctx context.Context, fn func(edge Edge) bool) error
}

// VectorReader is the vector half of a View.
// EachVector yields only memories whose stored vector is in the named cohort
// and is finite; a missing, superseded or unusable vector is skipped, and the
// counts in VectorCohorts explain what was skipped without exposing a vector.
// The yielded slice is the snapshot's own backing array: never write to it,
// never retain it past Release, and copy it if the projection keeps vector
// bytes. A projection that keeps scores rather than vectors keeps nothing.
//
// The archived flag is yielded with the vector — ruling 5 — so a projection
// that hides archived rows filters in the scan instead of paying a Memory
// lookup per candidate. Vector projections still key on Digest: both are
// memory fields.
type VectorReader interface {
	VectorCohorts(ctx context.Context) ([]VectorCohortStat, error)
	EachVector(ctx context.Context, cohort VectorCohort, fn func(id int64, vector []float32, archived bool) bool) error
}

// View is one database's read view at one Generation. It is valid with no lock
// held and stays valid until Release, because the state behind it is immutable
// once published. It is not a subscription: a newer Generation may publish at
// any moment, and the view keeps answering for the Generation it names.
// Release ends the borrow. After Release the projection owns nothing it read.
// Reading a released View is a defect: the implementation must detect it and
// fail the rebuild with cause projection_view_released rather than serve
// bytes it no longer holds a borrow on.
type View interface {
	Database() string
	Generation() Generation
	MemoryReader
	EdgeReader
	VectorReader
	Release()
}

// ViewSet is several databases acquired together, for the cross-database
// projections (citation reference resolution, crosslink reconciliation,
// multi-database recall). Every member's Generation was current at the one
// instant the set was acquired.
// A ViewSet is not a cross-database atomic write. It asserts only that each
// named Generation was current at acquisition, and a cross-database conclusion
// must carry the full set of Generations it was computed from. Databases are
// always explicitly named by the caller: nothing here enumerates the catalog
// and pulls in a database the caller did not ask for.
type ViewSet interface {
	Databases() []string
	View(database string) (View, bool)
	Generations() []Generation
	Release()
}

// ProjectionSource is what the Store owes a projection. The Store takes and
// releases its own mutex inside each of these calls and never calls a
// projection while holding it.
// An absent, unreadable or catalog-mismatched database is
// projection_unavailable. It is never an empty View: a projection must not be
// able to conclude "no citations" or "no neighbors" from a snapshot that
// failed to load.
type ProjectionSource interface {
	// DatabaseNames is the catalog's vocabulary — what a citation parser may
	// resolve a reference against — read without loading a snapshot and
	// without acquiring anything — ruling 2. Naming a database is not reading
	// it, so r52 stands: only an explicitly named database is ever read.
	DatabaseNames(ctx context.Context) ([]string, error)
	AcquireView(ctx context.Context, database string) (View, error)
	// AcquireViews is all-or-nothing — ruling 7: no partial set, no silently
	// missing member. A consumer wanting per-role provenance, such as scoped
	// bootstrap, calls AcquireView per role and reports each role's Generation.
	AcquireViews(ctx context.Context, databases []string) (ViewSet, error)
	CurrentGeneration(ctx context.Context, database string) (Generation, error)
}

// ProjectionState is the state a projection reports for one database, and the
// whole failure vocabulary a consumer sees. Empty means never built. Ready
// means built at a Generation that was current when last checked. Rebuilding
// means a rebuild is in flight and the previous state, if any, is still the
// answer. Stale means built at a Generation that is no longer current.
// Unavailable means the projection cannot answer: the source failed to load, a
// rebuild failed, or a bound refused publication.
type ProjectionState string

const (
	ProjectionEmpty       ProjectionState = "empty"
	ProjectionReady       ProjectionState = "ready"
	ProjectionRebuilding  ProjectionState = "rebuilding"
	ProjectionStale       ProjectionState = "stale"
	ProjectionUnavailable ProjectionState = "unavailable"
)

// Freshness is what a consumer requires of a projection read. Current means
// rebuild to the current Generation first, or refuse; Stamped means answer
// from the built Generation and name it. There is no third option: stale
// derived state is never presented as current.
//
// There is no AcquireViewAt — ruling 1: keeping an older snapshot alive to
// rebuild against later is holding bytes past a Generation. So Stamped is for
// projections whose answer is self-contained (citations, similarity,
// footprints), and recall is Current-only in v1, shaping its output from the
// View it rebuilt against inside the one call.
type Freshness string

const (
	FreshnessCurrent Freshness = "current"
	FreshnessStamped Freshness = "stamped"
)

// Failure causes carried in the UnderlyingCause of the typed error a
// projection surfaces. projection_stale maps to ERR-GENERATION-STALE; the
// others map to ERR-ROUTE-UNAVAILABLE, distinguished by cause. A cancelled
// context propagates its own error unchanged and leaves the previous state
// intact.
const (
	CauseProjectionStale         = "projection_stale"
	CauseProjectionRebuilding    = "projection_rebuilding"
	CauseProjectionUnavailable   = "projection_unavailable"
	CauseProjectionBoundExceeded = "projection_bound_exceeded"
	CauseProjectionViewReleased  = "projection_view_released"
)

// Retention and size bounds every projection observes. A rebuild that would
// exceed a bound stops and reports projection_bound_exceeded; it never trims
// silently and never publishes a partial result as complete. Derived state is
// one built Generation plus one in-flight rebuild per database, nothing older.
const (
	ProjectionMaxRetainedBytes       = 64 << 20
	ProjectionMaxEntries             = 2_000_000
	ProjectionMaxRetainedGenerations = 1
	ProjectionMaxViewSetDatabases    = 16
)

// ProjectionFootprint is what a projection reports about its own retained
// state, for the Admin surface and the bound checks. Entries and ApproxBytes
// are its own accounting of what it holds, not a snapshot measurement.
type ProjectionFootprint struct {
	ProjectionName string
	Built          Generation
	// BuiltSet is the whole Generation set a cross-database projection built
	// from — ruling 3 — and is empty for a single-database projection.
	BuiltSet      []Generation
	State         ProjectionState
	Entries       int
	ApproxBytes   int64
	BuiltAt       string
	RebuildMillis int64
}

// Projection is what each ported algorithm implements once, so the Admin
// surface, the tool face and the maintenance family drive eight projections
// through one shape.
// Rebuild reads the given View and publishes derived state stamped with that
// View's Generation. It is whole-view and deterministic: the same Generation
// must produce identical state on a repeat rebuild. A projection may maintain
// state incrementally within a Generation only if a full rebuild of that same
// Generation still produces identical state.
//
// Stamp reports what is built, its state, and the non-snapshot inputs it was
// built under — ruling 4. Discard drops one database's derived state and the
// bytes behind it. Rebuild never writes to the Store, never persists its
// result, and never calls another projection's Rebuild.
type Projection interface {
	ProjectionName() string
	Stamp(database string) (Generation, ProjectionState, BuiltUnder)
	Rebuild(ctx context.Context, view View) error
	Discard(database string)
	Footprint(database string) ProjectionFootprint
}

// SetProjection is the cross-database half of the seam — ruling 3 — and only
// citations and crosslink implement it, the two whose conclusions are
// inherently set-scoped. There is no third interface, and one state is held
// under one form, never both. RebuildSet reads the ViewSet it is handed and
// publishes state stamped with every member Generation; StampSet reports that
// set under one state, because a cross-database conclusion is only as fresh as
// its stalest member. Every Projection rule holds: no writes, no bytes past
// those Generations, no nested locks, no partial publication.
type SetProjection interface {
	RebuildSet(ctx context.Context, views ViewSet) error
	StampSet() ([]Generation, ProjectionState)
}
