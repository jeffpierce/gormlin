package palace

// citation_edges_plan.go - the stored citation edges one memory's text asks
// for, and the two appliers that make the stored rows match.
//
// Gormlin-native. Behavior reference only: the quarry's reconcileCitationDelta
// (gormlin-app dbmanager_citations.go), which wrote a directional "references"
// row of citation class, strength 1, CreatedBy "auto-ref" for each resolved
// ref (same database as a graph row, other database as a crosslink) and
// unlinked refs the text no longer names. Here the delta is desired-versus-
// stored for one source, so a write, a retry and a backfill are the same
// idempotent step. Only class citation + relation references rows are read,
// added or removed; a manual (semantic) row for the same pair is never touched.

import (
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const citationEdgeCreatedBy = "auto-ref"

var errCitationCrosslinkBound = errors.New("crosslink_bound_exceeded")

// citationSourcePlan is what one source memory's text asks for now.
type citationSourcePlan struct {
	source MemoryRef
	local  map[int64]struct{}     // same-database targets that exist
	cross  map[MemoryRef]struct{} // other-database targets that exist
	// unavailable names each cited database that could not be read, with the
	// read error. Rows into those databases are neither added nor removed.
	unavailable map[string]string
	dangling    int // cited memory absent from a readable database
	outOfScope  int // refs into an unavailable database
	selfRefs    int
	// deleted is set when the source memory no longer exists: its citation
	// crosslinks INTO it are dropped too, like the same-database rows
	// deleteMemoryEdges drops (quarry DropCrossCitationsFor).
	deleted bool
}

// planCitationSource resolves memory's refs, subject before content, self refs
// and URLs skipped (ResolveRefs' rules). A nil (deleted) or archived memory
// asks for no edges. own is the source's database; load reads any other.
func planCitationSource(source MemoryRef, memory *Memory, vocabulary map[string]bool, own *snapshotData, load func(string) (*snapshotData, error)) citationSourcePlan {
	plan := citationSourcePlan{source: source, local: map[int64]struct{}{}, cross: map[MemoryRef]struct{}{}, unavailable: map[string]string{}, deleted: memory == nil}
	if memory == nil || memory.IsArchived {
		return plan
	}
	resolved, ordered := resolveOrderedRefs(source, memory.Subject, memory.Content, vocabulary, nil)
	plan.selfRefs = resolved.SelfRefs
	for _, ref := range ordered {
		if ref.Database == source.Database {
			if crosslinkMemoryExists(own, ref.ID) {
				plan.local[ref.ID] = struct{}{}
			} else {
				plan.dangling++
			}
			continue
		}
		engine, err := load(ref.Database)
		if err != nil {
			plan.outOfScope++
			plan.unavailable[ref.Database] = err.Error()
			continue
		}
		if crosslinkMemoryExists(engine, ref.ID) {
			plan.cross[ref] = struct{}{}
		} else {
			plan.dangling++
		}
	}
	return plan
}

func isCitationEdge(edge *Edge) bool {
	return edge != nil && edge.Class == EdgeClassCitation && edge.RelationType == string(RelationReferences)
}

func isCitationCrosslink(edge *CrossDBEdge) bool {
	return edge != nil && edge.Class == EdgeClassCitation && edge.RelationType == string(RelationReferences)
}

// applyLocalCitationEdges makes the source's citation out-edges in engine
// equal plan.local and returns the rows added and removed. Slices are rebuilt,
// never edited in place, because a cloned snapshot may share them.
func applyLocalCitationEdges(engine *snapshotData, plan citationSourcePlan, now time.Time, writer *seam.WriterStamp) (added, removed int) {
	id := plan.source.ID
	stored := map[int64]bool{}
	drop := map[int64]bool{}
	for _, edge := range engine.OutEdges[id] {
		if !isCitationEdge(edge) || edge.SourceID != id {
			continue
		}
		if _, want := plan.local[edge.TargetID]; !want || stored[edge.TargetID] {
			drop[edge.TargetID] = true
		}
		stored[edge.TargetID] = true
	}
	if len(drop) > 0 {
		removed = removeLocalCitationRows(engine, id, drop, plan.local)
	}
	targets := make([]int64, 0, len(plan.local))
	for target := range plan.local {
		if !stored[target] {
			targets = append(targets, target)
		}
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
	for _, target := range targets {
		edge := &Edge{SourceID: id, TargetID: target, RelationType: string(RelationReferences), Class: EdgeClassCitation,
			Strength: 1, CreatedAt: now, CreatedBy: citationEdgeCreatedBy, AuthoredBy: writer}
		engine.OutEdges[id] = append(append([]*Edge(nil), engine.OutEdges[id]...), edge)
		engine.InEdges[target] = append(append([]*Edge(nil), engine.InEdges[target]...), edge)
		added++
	}
	return added, removed
}

// removeLocalCitationRows drops the source's citation rows into the drop
// targets, keeping one row for a target that is still wanted (a duplicate).
func removeLocalCitationRows(engine *snapshotData, id int64, drop map[int64]bool, want map[int64]struct{}) int {
	removed := 0
	kept := make([]*Edge, 0, len(engine.OutEdges[id]))
	seen := map[int64]bool{}
	for _, edge := range engine.OutEdges[id] {
		if isCitationEdge(edge) && edge.SourceID == id && drop[edge.TargetID] {
			if _, wanted := want[edge.TargetID]; wanted && !seen[edge.TargetID] {
				seen[edge.TargetID] = true
				kept = append(kept, edge)
				continue
			}
			removed++
			continue
		}
		kept = append(kept, edge)
	}
	engine.OutEdges[id] = kept
	for target := range drop {
		inbound := make([]*Edge, 0, len(engine.InEdges[target]))
		for _, edge := range engine.InEdges[target] {
			if isCitationEdge(edge) && edge.SourceID == id && edge.TargetID == target && !keptEdge(kept, edge) {
				continue
			}
			inbound = append(inbound, edge)
		}
		engine.InEdges[target] = inbound
	}
	return removed
}

func keptEdge(kept []*Edge, edge *Edge) bool {
	for _, candidate := range kept {
		if candidate == edge {
			return true
		}
	}
	return false
}

// applyCrossCitationEdges makes the source's citation crosslinks in state
// equal plan.cross. Rows into an unavailable database are kept as they are.
// A deleted source also loses the citation crosslinks that point at it.
func applyCrossCitationEdges(state *crosslinkState, plan citationSourcePlan, now time.Time, writer *seam.WriterStamp) (added, removed int, err error) {
	src := plan.source
	stored := map[MemoryRef]bool{}
	kept := make([]*CrossDBEdge, 0, len(state.edges))
	for _, edge := range state.edges {
		if edge != nil && isCitationCrosslink(edge) && edge.SourceDB == src.Database && edge.SourceID == src.ID && edge.TargetDB != src.Database {
			target := MemoryRef{Database: edge.TargetDB, ID: edge.TargetID}
			_, want := plan.cross[target]
			_, unknown := plan.unavailable[edge.TargetDB]
			if unknown || (want && !stored[target]) {
				stored[target] = true
				kept = append(kept, edge)
				continue
			}
			removed++
			continue
		}
		if plan.deleted && isCitationCrosslink(edge) && edge.TargetDB == src.Database && edge.TargetID == src.ID {
			removed++
			continue
		}
		kept = append(kept, edge)
	}
	if removed > 0 {
		state.edges = kept
	}
	targets := make([]MemoryRef, 0, len(plan.cross))
	for target := range plan.cross {
		if !stored[target] {
			targets = append(targets, target)
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Database != targets[j].Database {
			return targets[i].Database < targets[j].Database
		}
		return targets[i].ID < targets[j].ID
	})
	for _, target := range targets {
		if state.count() >= crosslinkCapacityBound {
			return added, removed, errCitationCrosslinkBound
		}
		state.appendRow(&CrossDBEdge{SourceDB: src.Database, SourceID: src.ID, TargetDB: target.Database, TargetID: target.ID,
			RelationType: string(RelationReferences), Class: EdgeClassCitation, Strength: 1, CreatedAt: now,
			CreatedBy: citationEdgeCreatedBy, AuthoredBy: writer})
		added++
	}
	return added, removed, nil
}

// removeOrphanCrossCitations drops citation crosslinks whose source or target
// memory in database no longer exists (a delete whose follow-up never landed).
func removeOrphanCrossCitations(state *crosslinkState, database string, engine *snapshotData) int {
	kept := make([]*CrossDBEdge, 0, len(state.edges))
	removed := 0
	for _, edge := range state.edges {
		if isCitationCrosslink(edge) && ((edge.SourceDB == database && !crosslinkMemoryExists(engine, edge.SourceID)) ||
			(edge.TargetDB == database && !crosslinkMemoryExists(engine, edge.TargetID))) {
			removed++
			continue
		}
		kept = append(kept, edge)
	}
	if removed > 0 {
		state.edges = kept
	}
	return removed
}

// citationOutEdges copies the source's citation out-edges for a journal frame.
func citationOutEdges(engine *snapshotData, id int64) []Edge {
	var out []Edge
	for _, edge := range engine.OutEdges[id] {
		if isCitationEdge(edge) && edge.SourceID == id {
			out = append(out, *edge)
		}
	}
	return out
}

// replaceCitationEdges is the journal replay of a citationEdgeFrame.
func replaceCitationEdges(engine *snapshotData, frame citationEdgeFrame) {
	id := frame.SourceID
	drop := map[int64]bool{}
	for _, edge := range engine.OutEdges[id] {
		if isCitationEdge(edge) && edge.SourceID == id {
			drop[edge.TargetID] = true
		}
	}
	removeLocalCitationRows(engine, id, drop, nil)
	for i := range frame.Edges {
		edge := frame.Edges[i]
		engine.OutEdges[id] = append(engine.OutEdges[id], &edge)
		engine.InEdges[edge.TargetID] = append(engine.InEdges[edge.TargetID], &edge)
	}
}

// citationEdgeFrame rides on a journal frame: after the memory is applied,
// SourceID's citation out-edges are replaced with Edges.
type citationEdgeFrame struct {
	SourceID int64
	Edges    []Edge
}
