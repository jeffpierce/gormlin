//go:build !palacescale

package palace

// corpusinc_review2_aba_test.go - corpusinc_review attempt 2 (Prime's ABA
// question on e67925315), end to end through the derivation. Each round
// publishes the next engine the way a mutation does (every record it does not
// change shared), but frees the replaced records BEFORE allocating their
// successors: the old engine and its View are dropped and collected first, then
// the new records are allocated in the old ones' order, so the allocator hands
// the freed addresses back and many a memory's new record (new text) lands at
// the very address its marked record had. The retained corpus is then derived
// through recallCorpusFor and compared with a fresh full build over the same
// View (cr2CorpusDiff: pool values, tf/df/lengths, rankings, anchors). Edge
// rows are replaced the same way, so the claims and the exclusion are derived
// across reused edge addresses too.

import (
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cr2ABAMemory(id int64, round int) *Memory {
	words := []string{cr2Vocab[(int(id)+round)%len(cr2Vocab)], cr2Vocab[(int(id)*7+round*3)%len(cr2Vocab)], fmt.Sprintf("r%d", round)}
	return &Memory{ID: id, Subject: words[0], Content: fmt.Sprintf("%s %s %s sky:%d", words[0], words[1], words[2], id),
		Keywords: []string{words[1]}, IsArchived: (int(id)+round)%9 == 0, UpdatedAt: time.Unix(int64(round), id)}
}

func cr2ABAEdge(src, dst int64, round int) *Edge {
	relation := []RelationType{RelationSupersedes, RelationDuplicateOf, RelationRelatesTo}[(int(src)+round)%3]
	return &Edge{SourceID: src, TargetID: dst, RelationType: string(relation), Class: EdgeClassSemantic, Strength: 0.5,
		CreatedAt: time.Unix(1700000000+int64(round), 0)}
}

func cr2ABASnap(memories map[int64]*Memory, out map[int64][]*Edge) *snapshotData {
	in := map[int64][]*Edge{}
	for _, rows := range out {
		for _, row := range rows {
			in[row.TargetID] = append(in[row.TargetID], row)
		}
	}
	return &snapshotData{Name: "dex", Memories: memories, OutEdges: out, InEdges: in}
}

func TestCorpusincReview2DerivationAcrossReusedAddresses(t *testing.T) {
	cr2Heavy(t)
	const n = 400
	quiet := slog.New(slog.DiscardHandler)
	dec := &cr2Decisions{counts: map[string]int{}}
	authority := NewAuthorityProjection(nil, quiet)
	svc := NewRecallService(nil, nil, authority, authority, slog.New(cr2Handler{d: dec}))
	svc.deltaFloor = 1 << 20 // always derive: the overlay grows the whole run
	fresh := NewRecallService(nil, nil, authority, authority, quiet)
	memories, out := map[int64]*Memory{}, map[int64][]*Edge{}
	for id := int64(1); id <= n; id++ {
		memories[id] = cr2ABAMemory(id, 0)
		if id%5 == 0 {
			out[id] = []*Edge{cr2ABAEdge(id, id-1, 0)}
		}
	}
	var sameID, sameEdge, compared int
	rounds := cr2Env("GORMLIN_CR2_ABA_ROUNDS", 20)
	for round := 0; round < rounds; round++ {
		snap := cr2ABASnap(memories, out)
		view := newStoreView("dex", Generation{Database: "dex", Sequence: uint64(round + 1), Digest: fmt.Sprintf("aba-%d", round)}, snap, quiet)
		for _, normalized := range []recallNormalized{
			{Filter: RecallPoolFilter{Archive: "active"}, Intent: AuthorityIntentCurrent},
			{Filter: RecallPoolFilter{Archive: "all"}, Intent: AuthorityIntentHistorical},
		} {
			held, _, err := svc.recallCorpusFor(t.Context(), view, normalized, seam.PalaceEmbeddingProfile{}, svc.log)
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
			built, err := fresh.buildRecallCorpus(t.Context(), view, normalized, seam.PalaceEmbeddingProfile{}, quiet)
			if err != nil {
				t.Fatalf("round %d: build: %v", round, err)
			}
			if diff := cr2CorpusDiff(held, built); diff != "" {
				t.Fatalf("round %d %s/%s (%d same-id address reuses so far): the derived corpus differs from a full build: %s",
					round, normalized.Filter.Archive, normalized.Intent, sameID, diff)
			}
			compared++
		}
		// The next engine: a quarter of the memories and a third of the edge
		// rows replaced. Record the addresses, drop this engine and its View
		// and collect, then allocate the successors in ascending id order.
		addr, edgeAddr := map[int64]uintptr{}, map[int64]uintptr{}
		next, nextOut := map[int64]*Memory{}, map[int64][]*Edge{}
		var replaced, replacedEdges []int64
		for id, m := range memories {
			if (int(id)*31+round*17)%4 == 0 {
				addr[id] = uintptr(unsafe.Pointer(m))
				replaced = append(replaced, id)
			} else {
				next[id] = m
			}
		}
		for id, rows := range out {
			if (int(id)+round)%3 == 0 {
				edgeAddr[id] = uintptr(unsafe.Pointer(rows[0]))
				replacedEdges = append(replacedEdges, id)
			} else {
				nextOut[id] = rows
			}
		}
		view.Release()
		snap, view, memories, out = nil, nil, nil, nil
		runtime.GC()
		runtime.GC()
		slices.Sort(replaced)
		slices.Sort(replacedEdges)
		for _, id := range replaced {
			m := cr2ABAMemory(id, round+1)
			if uintptr(unsafe.Pointer(m)) == addr[id] {
				sameID++
			}
			next[id] = m
		}
		for _, id := range replacedEdges {
			row := cr2ABAEdge(id, id-1-int64(round%3), round+1)
			if uintptr(unsafe.Pointer(row)) == edgeAddr[id] {
				sameEdge++
			}
			nextOut[id] = []*Edge{row}
		}
		memories, out = next, nextOut
	}
	dec.mu.Lock()
	defer dec.mu.Unlock()
	t.Logf("%d rounds, %d corpora equal to a full build; a memory's new record landed at its marked record's address %d times, an edge row %d times; decisions %v; WARN+ %v",
		rounds, compared, sameID, sameEdge, dec.counts, dec.warns)
	if sameID+sameEdge == 0 { // GORMLIN_CR2_ABA_ROUNDS=200 alone: 1,556 memory and 53 edge reuses
		t.Fatalf("no new record ever landed at its marked record's address: the ABA case was not exercised")
	}
}
