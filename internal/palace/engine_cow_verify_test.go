//go:build !palacescale

package palace

// Every copy-on-write commit any test in this package makes is checked here:
// from the moment its candidate is shared from base (engine_cow.go) to the
// moment that candidate is published, base (the engine every reader still
// holds) must not change. A commit that writes a map it did not copy first
// would change it under its readers; this names the commit, the database and
// the map the first time any test does that. The scale harness (tag
// palacescale) leaves it off: it copies every map of base per commit.

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
)

func init() { cowVerify = verifyBaseUnwritten }

// baseImages holds, per commit in flight, a copy of every map its base
// reaches, taken when the candidate was shared.
var baseImages sync.Map // *engineCOW -> *engineMapsImage

type engineMapsImage struct {
	memories             map[int64]*Memory
	outEdges, inEdges    map[int64][]*Edge
	browserImports       map[string]browserAnswerImport
	instructionSnapshots map[string]instructionSnapshot
	receipts             map[string]semanticEmbeddingReceipt
	autoEmbeds           map[int64]autoEmbedJob
	indexRuns            map[string]indexRun
	graphReceipts        map[string]graphMutationReceipt
}

func verifyBaseUnwritten(c *engineCOW, published bool) {
	if !published {
		baseImages.Store(c, imageEngineMaps(c.base))
		return
	}
	image, ok := baseImages.LoadAndDelete(c)
	if !ok {
		return
	}
	if field := image.(*engineMapsImage).differs(c.base); field != "" {
		panic(fmt.Sprintf("commit %s on %q wrote its published base: %s changed (copied: %v)", c.op, c.database, field, c.copied))
	}
}

func imageEngineMaps(snap *snapshotData) *engineMapsImage {
	runs := make(map[string]indexRun, len(snap.IndexRuns))
	for id, run := range snap.IndexRuns {
		runs[id] = cloneIndexRun(run)
	}
	return &engineMapsImage{memories: maps.Clone(snap.Memories), outEdges: cloneEdgeRows(snap.OutEdges),
		inEdges: cloneEdgeRows(snap.InEdges), browserImports: maps.Clone(snap.BrowserImports),
		instructionSnapshots: maps.Clone(snap.InstructionSnapshots), receipts: maps.Clone(snap.EmbeddingReceipts),
		autoEmbeds: maps.Clone(snap.AutoEmbeds), indexRuns: runs, graphReceipts: maps.Clone(snap.GraphReceipts)}
}

func cloneEdgeRows(in map[int64][]*Edge) map[int64][]*Edge {
	out := make(map[int64][]*Edge, len(in))
	for id, edges := range in {
		out[id] = slices.Clone(edges)
	}
	return out
}

// differs names the first map of snap that no longer equals the image.
func (m *engineMapsImage) differs(snap *snapshotData) string {
	edgeRows := func(a, b map[int64][]*Edge) bool { return maps.EqualFunc(a, b, slices.Equal[[]*Edge]) }
	deep := func(a, b any) bool { return reflect.DeepEqual(a, b) }
	switch {
	case !maps.Equal(m.memories, snap.Memories):
		return "Memories"
	case !edgeRows(m.outEdges, snap.OutEdges):
		return "OutEdges"
	case !edgeRows(m.inEdges, snap.InEdges):
		return "InEdges"
	case !maps.EqualFunc(m.browserImports, snap.BrowserImports, func(a, b browserAnswerImport) bool { return deep(a, b) }):
		return "BrowserImports"
	case !maps.EqualFunc(m.instructionSnapshots, snap.InstructionSnapshots, func(a, b instructionSnapshot) bool { return deep(a, b) }):
		return "InstructionSnapshots"
	case !maps.EqualFunc(m.receipts, snap.EmbeddingReceipts, func(a, b semanticEmbeddingReceipt) bool { return deep(a, b) }):
		return "EmbeddingReceipts"
	case !maps.Equal(m.autoEmbeds, snap.AutoEmbeds):
		return "AutoEmbeds"
	case !maps.EqualFunc(m.graphReceipts, snap.GraphReceipts, func(a, b graphMutationReceipt) bool { return deep(a, b) }):
		return "GraphReceipts"
	}
	if len(m.indexRuns) != len(snap.IndexRuns) {
		return "IndexRuns"
	}
	for id, run := range snap.IndexRuns {
		was, ok := m.indexRuns[id]
		if !ok || !maps.Equal(was.Targets, run.Targets) || !maps.Equal(was.Issues, run.Issues) {
			return "IndexRuns[" + id + "] targets or issues"
		}
		was.Targets, was.Issues, run.Targets, run.Issues = nil, nil, nil, nil
		if !reflect.DeepEqual(was, run) {
			return "IndexRuns[" + id + "]"
		}
	}
	return ""
}
