package palace

// projection_view.go — the View and ViewSet a projection reads.
//
// W-native file, written by the Store owner alongside projection_source.go.
// projection.go declares View, ViewSet and their rules; this is the only
// implementation. Seam ruling 5 is here: EachVector yields the archived flag
// with the vector, so an archive filter costs no second lookup.
//
// A view holds a private decoded copy of one published snapshot. Reads take no
// Store lock, because nothing can rewrite that copy. Release drops it: after
// Release the view answers nothing and holds nothing, and a read after Release
// is reported as a defect (projection_view_released) rather than served as an
// empty answer, because "no neighbors" and "I let go of the bytes" are not the
// same conclusion.

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"sync"
)

type storeView struct {
	database   string
	generation Generation
	log        *slog.Logger

	// ids is ascending memory order, precomputed so every walk over this
	// Generation is identical. edgeCount is the logical out-edge row count.
	ids       []int64
	edgeCount int
	malformed int

	mu       sync.Mutex
	snap     *snapshotData
	released bool
	faulted  bool
}

var _ View = (*storeView)(nil)

// newStoreView takes ownership of snap. A row whose stored ID disagrees with
// its index key, or a nil row, is left out of the walk and counted: handing a
// projection a record whose identity contradicts its own index would put a
// wrong memory ID into derived state. The count is reported at acquisition so
// the omission is observable rather than silent.
func newStoreView(database string, generation Generation, snap *snapshotData, log *slog.Logger) *storeView {
	view := &storeView{database: database, generation: generation, log: log, snap: snap,
		ids: make([]int64, 0, len(snap.Memories))}
	for id, memory := range snap.Memories {
		if memory == nil || memory.ID != id {
			view.malformed++
			continue
		}
		view.ids = append(view.ids, id)
	}
	sort.Slice(view.ids, func(i, j int) bool { return view.ids[i] < view.ids[j] })
	for _, edges := range snap.OutEdges {
		for _, edge := range edges {
			if edge != nil {
				view.edgeCount++
			}
		}
	}
	return view
}

func (v *storeView) Database() string       { return v.database }
func (v *storeView) Generation() Generation { return v.generation }

// Release ends the borrow and frees the decoded copy. It is idempotent.
func (v *storeView) Release() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.released = true
	v.snap = nil
	v.ids = nil
}

// borrow reports whether the view may still be read, and records the first
// read-after-release as a fault so the defect is in the log even when the
// caller ignored the zero value it got back.
func (v *storeView) borrow() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.released && v.snap != nil {
		return true
	}
	if !v.faulted {
		v.faulted = true
		if v.log != nil {
			v.log.Warn("palace projection view read after release", "module", "palace",
				"operation", "projection_read", "database", v.database,
				"generation_sequence", v.generation.Sequence,
				"generation_digest", projectionDigestPrefix(v.generation.Digest),
				"outcome", "refused", "cause", CauseProjectionViewReleased)
		}
	}
	return false
}

func (v *storeView) releasedError() error {
	return projectionUnavailable("The Palace projection view was already released.", CauseProjectionViewReleased)
}

func (v *storeView) MemoryCount() int {
	if !v.borrow() {
		return 0
	}
	return len(v.ids)
}

// MemoryIDs returns a copy: a projection that sorts or trims the result must
// not be able to disturb the order every other walk depends on.
func (v *storeView) MemoryIDs() []int64 {
	if !v.borrow() {
		return nil
	}
	return slices.Clone(v.ids)
}

func (v *storeView) Memory(id int64) (Memory, bool) {
	if !v.borrow() {
		return Memory{}, false
	}
	stored := v.snap.Memories[id]
	if stored == nil || stored.ID != id {
		return Memory{}, false
	}
	return *stored, true
}

// EachMemory walks ascending memory ID and stops early when fn returns false.
// A cancelled context propagates its own error and publishes nothing.
func (v *storeView) EachMemory(ctx context.Context, fn func(memory Memory) bool) error {
	if !v.borrow() {
		return v.releasedError()
	}
	for _, id := range v.ids {
		if err := memoryContext(ctx); err != nil {
			return err
		}
		stored := v.snap.Memories[id]
		if stored == nil {
			continue
		}
		if !fn(*stored) {
			return nil
		}
	}
	return nil
}

func (v *storeView) EdgeCount() int {
	if !v.borrow() {
		return 0
	}
	return v.edgeCount
}

// OutEdges and InEdges answer from the snapshot's own directed indexes, so a
// bidirectional link appears as the two stored rows it is.
func (v *storeView) OutEdges(id int64) []Edge {
	if !v.borrow() {
		return nil
	}
	return storedEdgeValues(v.snap.OutEdges[id])
}

func (v *storeView) InEdges(id int64) []Edge {
	if !v.borrow() {
		return nil
	}
	return storedEdgeValues(v.snap.InEdges[id])
}

func storedEdgeValues(edges []*Edge) []Edge {
	out := make([]Edge, 0, len(edges))
	for _, edge := range edges {
		if edge == nil {
			continue
		}
		out = append(out, *edge)
	}
	return out
}

// EachEdge walks the outgoing index only, so each logical row is yielded once,
// in the graph query's page order. graphEdgeLess is that order's one
// definition, shared with the query surface rather than restated here.
func (v *storeView) EachEdge(ctx context.Context, fn func(edge Edge) bool) error {
	if !v.borrow() {
		return v.releasedError()
	}
	ordered := make([]*Edge, 0, v.edgeCount)
	for _, edges := range v.snap.OutEdges {
		for _, edge := range edges {
			if edge != nil {
				ordered = append(ordered, edge)
			}
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return graphEdgeLess(ordered[i], ordered[j]) })
	for _, edge := range ordered {
		if err := memoryContext(ctx); err != nil {
			return err
		}
		if !fn(*edge) {
			return nil
		}
	}
	return nil
}
