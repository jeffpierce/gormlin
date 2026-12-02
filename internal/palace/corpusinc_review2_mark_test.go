//go:build !palacescale

package palace

// corpusinc_review2_mark_test.go - corpusinc_review attempt 2 (gormlin_bugs:580;
// Prime's ABA question on e67925315): recallEngineMark compares weak
// pointers, not pointers. A record that was marked, then freed, then followed
// by a NEW record at the very same address must never compare as the marked
// one. Each round marks an engine E0, publishes E1 sharing half its records
// (the other half replaced), drops E0 and collects, then publishes E2 from E1
// with new records for every id E1 replaced plus a few more, allocated in E0's
// order so the allocator hands back E0's freed slots. Every address reuse is
// counted: a same-id record at its marked address is exactly where a
// pointer-address mark would answer "unchanged" for a changed memory. The mark
// must report exactly the ids that changed, every edge-row change, and a new
// engine at a freed engine's address as a different engine.

import (
	"fmt"
	"runtime"
	"slices"
	"testing"
	"unsafe"
)

type cr2Marked struct {
	mark      *recallEngineMark
	memAddr   map[int64]uintptr
	edgeAddr  map[int64][]uintptr
	engAddr   uintptr
	e1        *snapshotData
	replaced  []int64 // ids E1 holds new records for
	edgeIDs   []int64 // ids whose edge rows E1 replaced
	sharedIDs []int64
}

func cr2Mem(id int64, gen int) *Memory {
	return &Memory{ID: id, Subject: fmt.Sprintf("subject %d g%d", id, gen), Content: fmt.Sprintf("content %d g%d kanto", id, gen),
		Keywords: []string{fmt.Sprintf("k%d", gen)}}
}

func cr2Edge(src int64, gen int) *Edge {
	return &Edge{SourceID: src, TargetID: src + 1, RelationType: string(RelationRelatesTo), Class: EdgeClassSemantic, Strength: float64(gen)}
}

// cr2MarkRound builds E0 and E1 and returns E0's mark and addresses; E0 is
// unreachable once it returns.
func cr2MarkRound(n int, round int) cr2Marked {
	e0 := &snapshotData{Memories: map[int64]*Memory{}, OutEdges: map[int64][]*Edge{}}
	for id := int64(1); id <= int64(n); id++ {
		e0.Memories[id] = cr2Mem(id, 0)
		if id%2 == 0 {
			e0.OutEdges[id] = []*Edge{cr2Edge(id, 0), cr2Edge(id, 0)}
		}
	}
	out := cr2Marked{mark: markEngine(e0), memAddr: map[int64]uintptr{}, edgeAddr: map[int64][]uintptr{},
		engAddr: uintptr(unsafe.Pointer(e0))}
	for id, m := range e0.Memories {
		out.memAddr[id] = uintptr(unsafe.Pointer(m))
	}
	for id, rows := range e0.OutEdges {
		for _, row := range rows {
			out.edgeAddr[id] = append(out.edgeAddr[id], uintptr(unsafe.Pointer(row)))
		}
	}
	e1 := &snapshotData{Memories: map[int64]*Memory{}, OutEdges: map[int64][]*Edge{}}
	for id, m := range e0.Memories {
		if (id+int64(round))%2 == 0 {
			out.replaced = append(out.replaced, id)
			e1.Memories[id] = cr2Mem(id, 1)
		} else {
			out.sharedIDs = append(out.sharedIDs, id)
			e1.Memories[id] = m
		}
	}
	for id, rows := range e0.OutEdges {
		if id%4 == int64(round%4) {
			out.edgeIDs = append(out.edgeIDs, id)
			e1.OutEdges[id] = []*Edge{cr2Edge(id, 1), cr2Edge(id, 1)}
		} else {
			e1.OutEdges[id] = rows
		}
	}
	slices.Sort(out.replaced)
	slices.Sort(out.edgeIDs)
	slices.Sort(out.sharedIDs)
	out.e1 = e1
	return out
}

func TestCorpusincReview2MarkNeverMistakesAReusedAddress(t *testing.T) {
	const n = 600
	var sameIDReuse, anyReuse, edgeSameReuse, engineReuse, rounds int
	for round := 0; round < 400 && (sameIDReuse < 300 || edgeSameReuse < 100 || engineReuse < 3); round++ {
		rounds++
		m := cr2MarkRound(n, round)
		runtime.GC()
		runtime.GC()
		// E2: new records, allocated in ascending id order like E0's, for
		// every id E1 replaced and every third shared id.
		e2 := &snapshotData{Memories: map[int64]*Memory{}, OutEdges: map[int64][]*Edge{}}
		want := map[int64]bool{}
		for id := int64(1); id <= int64(n); id++ {
			_, replaced := slices.BinarySearch(m.replaced, id)
			if replaced || id%3 == 0 {
				e2.Memories[id] = cr2Mem(id, 2)
				want[id] = true
			} else {
				e2.Memories[id] = m.e1.Memories[id]
			}
		}
		edgesChanged := false
		for id, rows := range m.e1.OutEdges {
			if _, changed := slices.BinarySearch(m.edgeIDs, id); changed {
				rows = []*Edge{cr2Edge(id, 2), cr2Edge(id, 2)}
				edgesChanged = true
			}
			e2.OutEdges[id] = rows
		}
		engAddr := uintptr(unsafe.Pointer(e2))
		addrs := map[uintptr]bool{}
		for _, a := range m.memAddr {
			addrs[a] = true
		}
		for id, p := range e2.Memories {
			a := uintptr(unsafe.Pointer(p))
			if want[id] && a == m.memAddr[id] {
				sameIDReuse++
			}
			if want[id] && addrs[a] {
				anyReuse++
			}
		}
		for id, rows := range e2.OutEdges {
			for i, row := range rows {
				if i < len(m.edgeAddr[id]) && uintptr(unsafe.Pointer(row)) == m.edgeAddr[id][i] && row.Strength == 2 {
					edgeSameReuse++
				}
			}
		}
		if engAddr == m.engAddr {
			engineReuse++
		}

		ids, total := m.mark.changedMemoryIDs(e2.Memories, n+1)
		var wantIDs []int64
		for id := range want {
			wantIDs = append(wantIDs, id)
		}
		slices.Sort(wantIDs)
		if total != len(wantIDs) || !slices.Equal(ids, wantIDs) {
			missed := 0
			for _, id := range wantIDs {
				if _, ok := slices.BinarySearch(ids, id); !ok {
					missed++
				}
			}
			t.Fatalf("round %d: the mark reports %d changed memories, want %d (%d changed ones reported unchanged)", round, total, len(wantIDs), missed)
		}
		if same := m.mark.sameEdgeRows(e2.OutEdges); same == edgesChanged {
			t.Fatalf("round %d: sameEdgeRows=%v with edges changed=%v", round, same, edgesChanged)
		}
		if m.mark.is(e2) {
			t.Fatalf("round %d: a new engine compares as the marked one (same address: %v)", round, engAddr == m.engAddr)
		}
		// The positive side: E1's shared records still compare as marked.
		if _, total := m.mark.changedMemoryIDs(m.e1.Memories, n+1); total != len(m.replaced) {
			t.Fatalf("round %d: against E1 the mark reports %d changed, want %d", round, total, len(m.replaced))
		}
		runtime.KeepAlive(e2)
	}
	t.Logf("rounds=%d memories/round=%d: same-id record at its marked (freed) address %d times, new record at any freed marked address %d, edge row at its marked address %d, engine at the marked engine's address %d; the mark reported every one changed",
		rounds, n, sameIDReuse, anyReuse, edgeSameReuse, engineReuse)
	// A big shared heap (the whole package suite) can keep the allocator off
	// these exact slots for memories; edge rows still land on theirs, and
	// corpusinc_review2_aba_test.go demands memory reuse on its own.
	if sameIDReuse+edgeSameReuse == 0 {
		t.Fatalf("the allocator never reused a marked address (same-id %d, edges %d): the ABA case was not exercised", sameIDReuse, edgeSameReuse)
	}
	// The engine itself: mark one, free it, allocate engines until one lands
	// at its address; that one must not be "the very engine" (a checkpoint
	// reuse would hand back the old corpus with no derivation at all).
	for try := 0; try < 50 && engineReuse == 0; try++ {
		mark, addr := cr2MarkOneEngine()
		runtime.GC()
		runtime.GC()
		kept := make([]*snapshotData, 0, 4096)
		for range 4096 {
			snap := &snapshotData{Memories: map[int64]*Memory{}}
			kept = append(kept, snap)
			if uintptr(unsafe.Pointer(snap)) == addr {
				engineReuse++
				if mark.is(snap) {
					t.Fatalf("a new engine at a freed marked engine's address compares as the marked engine")
				}
			}
		}
		runtime.KeepAlive(kept)
	}
	t.Logf("engine: a new engine landed at the freed marked engine's address %d times; is() said no every time", engineReuse)
	if engineReuse == 0 {
		t.Fatalf("no new engine ever landed at a freed marked engine's address")
	}
}

func cr2MarkOneEngine() (*recallEngineMark, uintptr) {
	snap := &snapshotData{Memories: map[int64]*Memory{1: cr2Mem(1, 0)}}
	return markEngine(snap), uintptr(unsafe.Pointer(snap))
}
