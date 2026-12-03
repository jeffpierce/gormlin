package palace

// recall_corpus_mark.go — Gormlin-native. What a retained recall corpus keeps
// of the published engine it was built from, so that a later Generation's
// corpus can be derived against it (recall_corpus_derive.go) without keeping
// that engine alive (corpusinc review of 616fe42a8, gormlin_bugs:580).
//
// 616fe42a8 kept the engine itself (recallCorpus.source was *snapshotData): a
// slot no recall used again pinned its whole Generation, every superseded
// memory's text and vectors with it, and the byte budget counted none of it
// (1,530 memories: 0.76 MB counted, 6.5 MB live at 300 words, 19.7 MB live at
// 1,200). The delta reads nothing from that engine but identity: was it the
// same engine, and which *Memory and *Edge records did it publish, compared by
// pointer (a mutation shares every record it does not change). A mark holds
// exactly those identities as weak pointers (package weak): two compare equal
// if and only if they were made from the same pointer, even after the record
// is collected, and a weak pointer never keeps its record alive. A mark costs
// one map entry and one 16-byte handle per memory and per edge row, and the
// corpus counts it (bytes).

import (
	"maps"
	"slices"
	"unsafe"
	"weak"
)

type recallEngineMark struct {
	engine   weak.Pointer[snapshotData]
	memories map[int64]weak.Pointer[Memory]
	// edges is every memory's out-edge rows in stored order; the lists share
	// one backing array.
	edges    map[int64][]weak.Pointer[Edge]
	edgeRows int
}

// weakHandleBytes is one weak handle: the runtime pads it to the tiny block
// size so it never shares a block (runtime.getOrAddWeakHandle).
const weakHandleBytes = 16

// markEngine marks snap, or returns nil for no engine (nothing to compare).
func markEngine(snap *snapshotData) *recallEngineMark {
	if snap == nil {
		return nil
	}
	m := &recallEngineMark{engine: weak.Make(snap), memories: make(map[int64]weak.Pointer[Memory], len(snap.Memories))}
	for id, memory := range snap.Memories {
		m.memories[id] = weak.Make(memory)
	}
	m.edges, m.edgeRows = markEdgeRows(snap.OutEdges)
	return m
}

func markEdgeRows(out map[int64][]*Edge) (map[int64][]weak.Pointer[Edge], int) {
	total := 0
	for _, rows := range out {
		total += len(rows)
	}
	flat := make([]weak.Pointer[Edge], 0, total)
	marks := make(map[int64][]weak.Pointer[Edge], len(out))
	for id, rows := range out {
		start := len(flat)
		for _, row := range rows {
			flat = append(flat, weak.Make(row))
		}
		marks[id] = flat[start:len(flat):len(flat)]
	}
	return marks, total
}

// is reports whether snap is the very engine m was made from.
func (m *recallEngineMark) is(snap *snapshotData) bool {
	return m != nil && snap != nil && m.engine == weak.Make(snap)
}

// changedMemoryIDs is every memory ID whose stored record differs between the
// marked engine and cur: total counts them all, ids lists them ascending
// while there are no more than limit (nil past it).
func (m *recallEngineMark) changedMemoryIDs(cur map[int64]*Memory, limit int) (ids []int64, total int) {
	note := func(id int64) {
		if total++; total <= limit {
			ids = append(ids, id)
		}
	}
	for id, memory := range cur {
		if m.memories[id] != weak.Make(memory) {
			note(id)
		}
	}
	for id := range m.memories {
		if _, kept := cur[id]; !kept {
			note(id)
		}
	}
	if total > limit {
		return nil, total
	}
	slices.Sort(ids)
	return ids, total
}

// sameEdgeRows reports whether cur holds the very edge rows m marked.
func (m *recallEngineMark) sameEdgeRows(cur map[int64][]*Edge) bool {
	if len(m.edges) != len(cur) {
		return false
	}
	for id, rows := range cur {
		marked, ok := m.edges[id]
		if !ok || len(marked) != len(rows) {
			return false
		}
		for i, row := range rows {
			if marked[i] != weak.Make(row) {
				return false
			}
		}
	}
	return true
}

// next is m moved to snap: the changed memories re-marked (m is only read),
// the edge rows re-marked when they changed, everything else shared.
func (m *recallEngineMark) next(snap *snapshotData, changed []int64, edgesChanged bool) *recallEngineMark {
	out := &recallEngineMark{engine: weak.Make(snap), memories: m.memories, edges: m.edges, edgeRows: m.edgeRows}
	if len(changed) > 0 {
		out.memories = maps.Clone(m.memories)
		for _, id := range changed {
			if memory, ok := snap.Memories[id]; ok {
				out.memories[id] = weak.Make(memory)
			} else {
				delete(out.memories, id)
			}
		}
	}
	if edgesChanged {
		out.edges, out.edgeRows = markEdgeRows(snap.OutEdges)
	}
	return out
}

// bytes is the heap the mark holds: its maps, the edge list array and a
// handle per marked record (a handle outlives its record while marked).
func (m *recallEngineMark) bytes() int64 {
	if m == nil {
		return 0
	}
	weakBytes := int64(unsafe.Sizeof(weak.Pointer[Memory]{}))
	n := goAllocBytes(int64(unsafe.Sizeof(*m))) + weakHandleBytes
	n += goMapBytes(len(m.memories), 8, weakBytes) + int64(len(m.memories))*weakHandleBytes
	n += goMapBytes(len(m.edges), 8, goSliceHeader) + goAllocBytes(int64(m.edgeRows)*weakBytes) + int64(m.edgeRows)*weakHandleBytes
	return n
}
