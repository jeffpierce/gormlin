package palace

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const citationDriftSourceBatch = 128

// Crosslink mutations publish a new, persisted state under Store.mu; the
// previous slice and rows stay immutable. Borrow only the pointer and
// revision under that lock, not a detached copy of the complete catalog.
type citationCrossRead struct {
	rows     []*CrossDBEdge
	revision *uint64
}

func (s *Store) citationCrossRows(ctx context.Context) (citationCrossRead, error) {
	if err := ctx.Err(); err != nil {
		return citationCrossRead{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var revision uint64
	if s.crosslinks == nil {
		return citationCrossRead{revision: &revision}, nil
	}
	revision = s.crosslinks.revision
	return citationCrossRead{rows: s.crosslinks.edges, revision: &revision}, nil
}

func (p *citationProjection) citationCrossSnapshot(ctx context.Context) (citationCrossRead, error) {
	if rows, ok := p.source.(interface {
		citationCrossRows(context.Context) (citationCrossRead, error)
	}); ok {
		return rows.citationCrossRows(ctx)
	}
	if _, ok := p.source.(CrosslinkRowSource); ok {
		return citationCrossRead{}, projectionUnavailable("Bounded Palace crosslink rows are unavailable for citation drift.", CauseProjectionUnavailable)
	}
	return citationCrossRead{}, nil
}

type citationDriftSource struct {
	local, cross map[MemoryRef]struct{}
}

func (r *citationPageRead) drift(cross citationCrossRead, reply *seam.PalaceCitationsReply) error {
	reply.CrosslinkRevision = cross.revision
	reply.Drift = make([]seam.PalaceCitationsDrift, len(r.scope)+1)
	crossGroup := len(r.scope)
	for i := range reply.Drift {
		row := &reply.Drift[i]
		row.Missing = []seam.PalaceCitationsPosting{}
		row.Extra = []seam.PalaceCitationsPosting{}
		row.Quarantined = string(CitationQuarantineNotObserved)
		if i == crossGroup {
			row.StoredUnavailable = cross.revision == nil
		} else {
			row.Database = r.scope[i]
		}
	}

	for i, db := range r.scope {
		view, _ := r.views.View(db)
		note := func(src, dst MemoryRef, group int, extra bool) {
			r.page.add(citationPageKey{Group: group, Source: src, Target: dst, Extra: extra})
			reply.VisibleTotal++
			addCitationDriftTotal(&reply.Drift[group], extra)
			if group != i {
				addCitationDriftTotal(&reply.Drift[i], extra)
			}
		}
		if err := r.driftDatabase(view, db, cross, i, crossGroup, note); err != nil {
			return err
		}
	}
	keys, next := r.page.finish()
	for _, key := range keys {
		post := wirePosting(key.Source, key.Target, r.exists(key.Target), inScope(r.scope, key.Target.Database))
		row := &reply.Drift[key.Group]
		if key.Extra {
			row.Extra = append(row.Extra, post)
		} else {
			row.Missing = append(row.Missing, post)
		}
	}
	reply.NextCursor = next
	return nil
}

func addCitationDriftTotal(row *seam.PalaceCitationsDrift, extra bool) {
	if extra {
		row.ExtraTotal++
	} else {
		row.MissingTotal++
	}
}

func (r *citationPageRead) driftDatabase(view View, db string, cross citationCrossRead, localGroup, crossGroup int,
	note func(MemoryRef, MemoryRef, int, bool)) error {
	if len(r.scope) == 1 {
		cross.rows = nil
	}
	// Walk the union of actual memories and stored source IDs. An orphan
	// stored edge is still extra; deriving the walk only from live memories
	// would incorrectly lose it. The next minimum batch is independent of
	// slice/map insertion order and handles sparse IDs without empty ranges.
	batchIDs := make([]int64, 0, citationDriftSourceBatch)
	for after := int64(0); ; {
		ids := batchIDs[:0]
		add := func(id int64) {
			if id <= after {
				return
			}
			at := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
			if at >= citationDriftSourceBatch || (at < len(ids) && ids[at] == id) {
				return
			}
			if len(ids) < citationDriftSourceBatch {
				ids = append(ids, 0)
			}
			copy(ids[at+1:], ids[at:])
			ids[at] = id
		}
		if err := eachCitationMemoryAfter(r.ctx, view, after, func(mem Memory) bool { add(mem.ID); return len(ids) < citationDriftSourceBatch }); err != nil {
			return err
		}
		if err := eachCitationLocalEdge(r.ctx, view, func(edge Edge) bool { add(edge.SourceID); return true }); err != nil {
			return err
		}
		if err := r.eachCitationCross(cross, db, func(source int64, _ MemoryRef) bool { add(source); return true }); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := r.driftBatch(view, db, cross, ids, localGroup, crossGroup, note); err != nil {
			return err
		}
		if len(ids) < citationDriftSourceBatch {
			return nil
		}
		after = ids[len(ids)-1]
	}
}

func (r *citationPageRead) driftBatch(view View, db string, cross citationCrossRead, ids []int64, localGroup, crossGroup int,
	note func(MemoryRef, MemoryRef, int, bool)) error {
	batch := r.lease.p.newCitationLease()
	defer batch.release()
	if err := batch.reserveScaled(r.ctx, len(ids), 2, 256); err != nil {
		return err
	}
	pairs := make(map[int64]*citationDriftSource, len(ids))
	for _, id := range ids {
		pairs[id] = &citationDriftSource{local: make(map[MemoryRef]struct{}), cross: make(map[MemoryRef]struct{})}
	}
	var sizeErr error
	put := func(set map[MemoryRef]struct{}, dst MemoryRef) bool {
		if _, ok := set[dst]; ok {
			return true
		}
		sizeErr = batch.reserve(r.ctx, 1, 96)
		if sizeErr != nil {
			return false
		}
		set[dst] = struct{}{}
		return true
	}
	localErr := eachCitationLocalEdge(r.ctx, view, func(edge Edge) bool {
		pair := pairs[edge.SourceID]
		return pair == nil || put(pair.local, MemoryRef{Database: db, ID: edge.TargetID})
	})
	if sizeErr != nil {
		return sizeErr
	}
	if localErr != nil {
		return localErr
	}
	crossErr := r.eachCitationCross(cross, db, func(source int64, target MemoryRef) bool {
		pair := pairs[source]
		return pair == nil || put(pair.cross, target)
	})
	if sizeErr != nil {
		return sizeErr
	}
	if crossErr != nil {
		return crossErr
	}
	for _, id := range ids {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		pair := pairs[id]
		src := MemoryRef{Database: db, ID: id}
		if mem, ok := view.Memory(id); ok && !mem.IsArchived {
			if err := r.resolve(db, mem, func(_ MemoryRef, refs ResolvedRefs, _ []MemoryRef) error {
				for _, target := range refs.Resolved {
					set, group := pair.local, localGroup
					if target.Database != db {
						if cross.revision == nil {
							continue
						}
						set, group = pair.cross, crossGroup
					}
					if _, found := set[target]; found {
						delete(set, target)
					} else {
						note(src, target, group, false)
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
		for dst := range pair.local {
			note(src, dst, localGroup, true)
		}
		for dst := range pair.cross {
			note(src, dst, crossGroup, true)
		}
	}
	return nil
}

func (r *citationPageRead) eachCitationCross(cross citationCrossRead, db string, fn func(int64, MemoryRef) bool) error {
	for _, edge := range cross.rows {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if isCitationCrosslink(edge) && edge.SourceDB == db && edge.TargetDB != db && inScope(r.scope, edge.TargetDB) &&
			seam.PalaceVisible(r.ctx, edge.SourceDB) && seam.PalaceVisible(r.ctx, edge.TargetDB) {
			if !fn(edge.SourceID, MemoryRef{Database: edge.TargetDB, ID: edge.TargetID}) {
				break
			}
		}
	}
	return nil
}

// These native view walks use the immutable indexes already borrowed from the
// Store. View.EachEdge sorts/copies *all* edges to provide its public order;
// drift is order-independent and must not pay that unbounded temporary cost.
func eachCitationLocalEdge(ctx context.Context, view View, fn func(Edge) bool) error {
	if v, ok := view.(*storeView); ok {
		if !v.borrow() {
			return v.releasedError()
		}
		for _, edges := range v.snap.OutEdges {
			for _, edge := range edges {
				if err := ctx.Err(); err != nil {
					return err
				}
				if isCitationEdge(edge) && !fn(*edge) {
					return nil
				}
			}
		}
		return nil
	}
	return view.EachEdge(ctx, func(edge Edge) bool { return !isCitationEdge(&edge) || fn(edge) })
}

func eachCitationMemoryAfter(ctx context.Context, view View, after int64, fn func(Memory) bool) error {
	if v, ok := view.(*storeView); ok {
		if !v.borrow() {
			return v.releasedError()
		}
		ids := v.walk().ids
		at := sort.Search(len(ids), func(i int) bool { return ids[i] > after })
		for _, id := range ids[at:] {
			if err := ctx.Err(); err != nil {
				return err
			}
			if row := v.snap.Memories[id]; row != nil && !fn(*row) {
				return nil
			}
		}
		return nil
	}
	return view.EachMemory(ctx, func(mem Memory) bool { return mem.ID <= after || fn(mem) })
}
