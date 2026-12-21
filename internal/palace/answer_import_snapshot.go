package palace

import (
	"maps"
	"net/url"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cloneSnapshot builds the next engine copy-on-write from a published one
// (gormlin_bugs:580 cost 4). It copies the top-level maps and shares every
// *Memory, *Edge and vector with in: a mutation replaces a memory or an edge
// slice in the copy and never writes through a shared one (engine_published.go
// states the invariant). Edge slices are clipped, so an append to one always
// reallocates instead of writing into in's backing array. Index runs are still
// copied whole, because their writers update a run's target maps in place.
func cloneSnapshot(in *snapshotData) *snapshotData {
	if in == nil {
		return &snapshotData{Memories: map[int64]*Memory{}, NextID: 1,
			OutEdges: map[int64][]*Edge{}, InEdges: map[int64][]*Edge{},
			BrowserImports: map[string]browserAnswerImport{}, InstructionSnapshots: map[string]instructionSnapshot{},
			EmbeddingReceipts: map[string]semanticEmbeddingReceipt{}, IndexRuns: map[string]indexRun{}, GraphReceipts: map[string]graphMutationReceipt{}, AutoEmbeds: map[int64]autoEmbedJob{}}
	}
	out := &snapshotData{Name: in.Name, NextID: in.NextID, GraphRevision: in.GraphRevision,
		PersistenceLineageID: in.PersistenceLineageID, AppliedWALSequence: in.AppliedWALSequence,
		Memories: maps.Clone(in.Memories), OutEdges: clippedEdgeIndex(in.OutEdges), InEdges: clippedEdgeIndex(in.InEdges),
		BrowserImports: maps.Clone(in.BrowserImports), InstructionSnapshots: maps.Clone(in.InstructionSnapshots),
		EmbeddingReceipts: maps.Clone(in.EmbeddingReceipts), IndexRuns: make(map[string]indexRun, len(in.IndexRuns)),
		GraphReceipts: maps.Clone(in.GraphReceipts), AutoEmbeds: maps.Clone(in.AutoEmbeds),
		LegacyBrowserHistoryCleared: in.LegacyBrowserHistoryCleared,
	}
	for runID, run := range in.IndexRuns {
		out.IndexRuns[runID] = cloneIndexRun(run)
	}
	ensureSnapshotMaps(out)
	return out
}

// clippedEdgeIndex copies an edge index, sharing each row and clipping each
// slice's capacity to its length.
func clippedEdgeIndex(in map[int64][]*Edge) map[int64][]*Edge {
	out := make(map[int64][]*Edge, len(in))
	for id, edges := range in {
		out[id] = slices.Clip(edges)
	}
	return out
}
func browserImportMemory(in seam.PalaceAnswerImport, id int64, now time.Time) Memory {
	return Memory{ID: id, MemoryType: "browser_answer", Subject: in.Subject,
		Content: in.Content, Private: true, CreatedAt: now, UpdatedAt: now,
		SourceType: "web", SourceContext: webProvenance(in.ObservedURL)}
}

// webProvenance names the page a web-derived memory came from: scheme, host
// and path. Credentials, the query and the fragment are dropped because they
// can carry tokens; the memory is not framed untrusted, only attributed.
func webProvenance(observed string) string {
	u, err := url.Parse(observed)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = nil, "", "", "", false
	return u.String()
}
