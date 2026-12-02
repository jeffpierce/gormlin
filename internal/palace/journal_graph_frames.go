package palace

// journal_graph_frames.go — graph frames (gormlin_bugs:582, jeff:228).
//
// A graph link or unlink used to checkpoint the whole database under the
// Store lock (~0.55 s at 30k memories; Holly's links took 1.3 s through the
// app). It now appends one journal frame of kind graph carrying only the edge
// change, and GraphRevision rides on the frame as on every frame.
//
// The change is replayed by the same function that built the commit's
// candidate (applyGraphEdgeDelta), on the same base, so replay is exact by
// construction; the package's tests check every graph commit anyway
// (journal_state_verify_test.go). A graph frame is a state frame for every
// rollback purpose: the wave 2 build (61309bc1d) refuses its action with its
// typed error, and a clean Close folds it into the snapshot first
// (store_close_checkpoint.go). Graph receipts are not written: command
// receipts were removed on 2026-10-28 (1028f00fd), so GraphReceipts never
// changes on this path and a commit that changed it would not be framed.

import (
	"errors"
)

const frameKindGraph = "graph"

// graphEdgeDelta is a graph frame's change: the semantic rows matching
// Removed leave their endpoint buckets, then Added rows are appended, each
// to OutEdges[SourceID] and InEdges[TargetID], in order.
type graphEdgeDelta struct {
	Removed []graphEdgeKey
	Added   []Edge
}

// graphEdgeKey names semantic rows by source, target and relation type.
type graphEdgeKey struct {
	SourceID, TargetID int64
	RelationType       string
}

func (k graphEdgeKey) pair() graphMutationPair {
	return graphMutationPair{source: k.SourceID, target: k.TargetID, relation: k.RelationType}
}

// applyGraphEdgeDelta applies d to snap, a private engine: MutateGraph's
// copy-on-write candidate, or the engine a replay is building. It touches
// only the endpoint buckets d names, and replaces a bucket's slice instead of
// writing into it (the candidate shares its slices with the published engine).
// A row with a missing endpoint is refused, not invented.
func applyGraphEdgeDelta(snap *snapshotData, d *graphEdgeDelta) error {
	if d == nil {
		return errors.New("palace: graph frame has no edge delta")
	}
	keys := make(map[graphMutationPair]struct{}, len(d.Removed))
	for _, k := range d.Removed {
		keys[k.pair()] = struct{}{}
	}
	for _, k := range d.Removed {
		withoutGraphRows(snap.OutEdges, k.SourceID, keys)
		withoutGraphRows(snap.InEdges, k.TargetID, keys)
	}
	for i := range d.Added {
		edge := d.Added[i]
		if snap.Memories[edge.SourceID] == nil || snap.Memories[edge.TargetID] == nil {
			return errors.New("palace: graph frame links an absent memory")
		}
		snap.OutEdges[edge.SourceID] = append(snap.OutEdges[edge.SourceID], &edge)
		snap.InEdges[edge.TargetID] = append(snap.InEdges[edge.TargetID], &edge)
	}
	return nil
}

// withoutGraphRows replaces index[bucket] with its rows minus the semantic
// rows keys name. A bucket that is absent stays absent; one emptied stays
// present and empty, as the full-scan unlink left it.
func withoutGraphRows(index map[int64][]*Edge, bucket int64, keys map[graphMutationPair]struct{}) {
	edges, ok := index[bucket]
	if !ok {
		return
	}
	kept := make([]*Edge, 0, len(edges))
	for _, edge := range edges {
		if edge != nil && edge.Class == EdgeClassSemantic {
			if _, hit := keys[graphMutationPair{source: edge.SourceID, target: edge.TargetID, relation: edge.RelationType}]; hit {
				continue
			}
		}
		kept = append(kept, edge)
	}
	index[bucket] = kept
}

// countGraphKeyRows counts the semantic rows keys name in their source
// buckets. Every writer files a row under OutEdges[SourceID], so this is the
// count the old scan of every bucket found, in O(the endpoints' degree).
func countGraphKeyRows(engine *snapshotData, keys []graphEdgeKey) int64 {
	set := make(map[graphMutationPair]struct{}, len(keys))
	for _, k := range keys {
		set[k.pair()] = struct{}{}
	}
	var count int64
	seen := map[int64]bool{}
	for _, k := range keys {
		if seen[k.SourceID] {
			continue
		}
		seen[k.SourceID] = true
		for _, edge := range engine.OutEdges[k.SourceID] {
			if edge != nil && edge.Class == EdgeClassSemantic {
				if _, hit := set[graphMutationPair{source: edge.SourceID, target: edge.TargetID, relation: edge.RelationType}]; hit {
					count++
				}
			}
		}
	}
	return count
}

// graphFrameRefused names why candidate is not base plus an edge change and
// one graph revision, or "" when a graph frame carries it exactly. O(1).
func graphFrameRefused(base, candidate *snapshotData) string {
	switch {
	case base.Name != candidate.Name || base.PersistenceLineageID != candidate.PersistenceLineageID ||
		base.AppliedWALSequence != candidate.AppliedWALSequence:
		return "identity_changed"
	case len(base.Memories) != len(candidate.Memories) || base.NextID != candidate.NextID:
		return "memory_set_changed"
	case candidate.GraphRevision != base.GraphRevision+1:
		return "graph_revision_not_next"
	case len(base.BrowserImports) != len(candidate.BrowserImports) || len(base.InstructionSnapshots) != len(candidate.InstructionSnapshots) ||
		len(base.GraphReceipts) != len(candidate.GraphReceipts) || len(base.EmbeddingReceipts) != len(candidate.EmbeddingReceipts) ||
		len(base.AutoEmbeds) != len(candidate.AutoEmbeds) || len(base.IndexRuns) != len(candidate.IndexRuns):
		return "other_state_changed"
	}
	return ""
}

// saveGraphLocked persists the candidate in s.engines[database], built from
// base by applyGraphEdgeDelta(delta), as one graph frame; a checkpoint only
// when a frame may not be used (stateFrameRefusedLocked) or cannot carry it.
func (s *Store) saveGraphLocked(database string, base *snapshotData, delta *graphEdgeDelta, command string) (stateCommit, error) {
	return s.commitStateFrameLocked(database, frameKindGraph, base, command, func(candidate *snapshotData) (*stateDelta, string) {
		if cause := graphFrameRefused(base, candidate); cause != "" {
			return nil, cause
		}
		return &stateDelta{Edges: delta}, ""
	})
}
