package palace

// store_delete_edges_test.go - deleteMemoryEdges touches only the buckets
// that can hold an edge to the deleted memory, and gives the engine the old
// every-bucket sweep gave (gormlin_bugs: delete walked every edge).

import (
	"bytes"
	"encoding/gob"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

// oldDeleteMemoryEdges is the function as it was: every bucket filtered.
func oldDeleteMemoryEdges(engine *snapshotData, id int64) {
	delete(engine.OutEdges, id)
	delete(engine.InEdges, id)
	for source, edges := range engine.OutEdges {
		engine.OutEdges[source] = filterEdges(edges, id, false)
	}
	for target, edges := range engine.InEdges {
		engine.InEdges[target] = filterEdges(edges, id, true)
	}
}

// randomEdgeGraph links n memories with random rows, each row in both indexes
// as the product stores it (one *Edge in OutEdges[source] and InEdges[target]).
// It has self-loops, bidirectional pairs, duplicate rows, buckets left empty
// and, when nils is set, nil rows in random buckets.
func randomEdgeGraph(rng *rand.Rand, n int, nils bool) *snapshotData {
	g := &snapshotData{OutEdges: map[int64][]*Edge{}, InEdges: map[int64][]*Edge{}}
	link := func(e *Edge) {
		g.OutEdges[e.SourceID] = append(g.OutEdges[e.SourceID], e)
		g.InEdges[e.TargetID] = append(g.InEdges[e.TargetID], e)
	}
	for rows := rng.Intn(n * 4); rows > 0; rows-- {
		s, t := int64(1+rng.Intn(n)), int64(1+rng.Intn(n))
		if rng.Intn(6) == 0 {
			t = s // self-loop
		}
		e := &Edge{SourceID: s, TargetID: t, RelationType: "r", Strength: rng.Float64()}
		link(e)
		switch rng.Intn(4) {
		case 0: // bidirectional pair
			link(&Edge{SourceID: t, TargetID: s, RelationType: "r", Strength: e.Strength, Bidirectional: true})
		case 1: // duplicate row, a different pointer with the same content
			dup := *e
			link(&dup)
		}
	}
	for b := rng.Intn(3); b > 0; b-- { // present but empty buckets
		g.OutEdges[int64(n+1+b)], g.InEdges[int64(n+1+b)] = []*Edge{}, []*Edge{}
	}
	if nils {
		for _, index := range []map[int64][]*Edge{g.OutEdges, g.InEdges} {
			for k := range index {
				if rng.Intn(3) == 0 {
					at := rng.Intn(len(index[k]) + 1)
					index[k] = slices.Insert(slices.Clone(index[k]), at, nil)
				}
			}
		}
	}
	return g
}

func copyIndex(index map[int64][]*Edge) map[int64][]*Edge {
	out := make(map[int64][]*Edge, len(index))
	for k, v := range index {
		out[k] = slices.Clone(v)
	}
	return out
}

func copyGraph(g *snapshotData) *snapshotData {
	return &snapshotData{OutEdges: copyIndex(g.OutEdges), InEdges: copyIndex(g.InEdges)}
}

func withoutNils(index map[int64][]*Edge) map[int64][]*Edge {
	out := make(map[int64][]*Edge, len(index))
	for k, v := range index {
		out[k] = slices.DeleteFunc(slices.Clone(v), func(e *Edge) bool { return e == nil })
		if v != nil && out[k] == nil {
			out[k] = []*Edge{}
		}
	}
	return out
}

// Without nil rows the new function leaves exactly the engine the old one
// left, for every id (present, absent, isolated), and never writes the slices
// it was given (they may be a published engine's).
func TestDeleteMemoryEdgesMatchesFullSweep(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		n := 2 + rng.Intn(12)
		g := randomEdgeGraph(rng, n, false)
		for id := int64(0); id <= int64(n+4); id++ {
			want, got := copyGraph(g), copyGraph(g)
			oldDeleteMemoryEdges(want, id)
			// got shares g's slices through a map copy: a write into one shows in g.
			shared := &snapshotData{OutEdges: maps.Clone(g.OutEdges), InEdges: maps.Clone(g.InEdges)}
			before := copyGraph(g)
			deleteMemoryEdges(shared, id)
			if !reflect.DeepEqual(g.OutEdges, before.OutEdges) || !reflect.DeepEqual(g.InEdges, before.InEdges) {
				t.Fatalf("seed %d id %d: deleteMemoryEdges wrote into a slice it was given", seed, id)
			}
			deleteMemoryEdges(got, id)
			if !reflect.DeepEqual(want.OutEdges, got.OutEdges) || !reflect.DeepEqual(want.InEdges, got.InEdges) {
				t.Fatalf("seed %d id %d: new engine differs from the full sweep\nout want %v\nout got  %v", seed, id, want.OutEdges, got.OutEdges)
			}
			if !reflect.DeepEqual(shared.OutEdges, got.OutEdges) || !reflect.DeepEqual(shared.InEdges, got.InEdges) {
				t.Fatalf("seed %d id %d: result depends on whether the slices were shared", seed, id)
			}
		}
	}
}

// With nil rows anywhere, the engines agree once nil rows are set aside: the
// new function sweeps them only from buckets it touches, so a nil row in a
// bucket the delete never reads stays where it was.
func TestDeleteMemoryEdgesNilRows(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		rng := rand.New(rand.NewSource(1000 + seed))
		n := 2 + rng.Intn(12)
		g := randomEdgeGraph(rng, n, true)
		for id := int64(1); id <= int64(n); id++ {
			want, got := copyGraph(g), copyGraph(g)
			oldDeleteMemoryEdges(want, id)
			touched := map[string]map[int64]bool{"out": {}, "in": {}}
			edgeBucketVisit = func(index string, bucket int64) { touched[index][bucket] = true }
			deleteMemoryEdges(got, id)
			edgeBucketVisit = nil
			if !reflect.DeepEqual(withoutNils(want.OutEdges), withoutNils(got.OutEdges)) || !reflect.DeepEqual(withoutNils(want.InEdges), withoutNils(got.InEdges)) {
				t.Fatalf("seed %d id %d: engines differ apart from nil rows", seed, id)
			}
			for name, index := range map[string]map[int64][]*Edge{"out": got.OutEdges, "in": got.InEdges} {
				orig := g.OutEdges
				if name == "in" {
					orig = g.InEdges
				}
				for bucket, edges := range index {
					if touched[name][bucket] {
						if slices.Contains(edges, nil) {
							t.Fatalf("seed %d id %d: touched %s bucket %d still has a nil row", seed, id, name, bucket)
						}
					} else if !reflect.DeepEqual(edges, orig[bucket]) {
						t.Fatalf("seed %d id %d: untouched %s bucket %d changed", seed, id, name, bucket)
					}
				}
			}
		}
	}
}

// The delete reads only id's neighbours, however many other buckets exist.
func TestDeleteMemoryEdgesTouchesOnlyNeighbours(t *testing.T) {
	for _, others := range []int64{10, 1000, 20000} {
		g := &snapshotData{OutEdges: map[int64][]*Edge{}, InEdges: map[int64][]*Edge{}}
		link := func(s, tgt int64) {
			e := &Edge{SourceID: s, TargetID: tgt, RelationType: "r"}
			g.OutEdges[s] = append(g.OutEdges[s], e)
			g.InEdges[tgt] = append(g.InEdges[tgt], e)
		}
		for i := int64(0); i < others; i++ { // unrelated chain, memory ids 100..
			link(100+i, 100+i+1)
		}
		link(1, 2) // 1 -> 2, 2 -> 1 (bidirectional pair), 3 -> 1, 1 -> 1, and a duplicate 1 -> 2
		link(2, 1)
		link(3, 1)
		link(1, 1)
		link(1, 2)
		visits := map[string]int{}
		edgeBucketVisit = func(index string, _ int64) { visits[index]++ }
		deleteMemoryEdges(g, 1)
		edgeBucketVisit = nil
		// Out buckets to filter: sources 2, 3. In buckets: target 2. Each once.
		if visits["out"] != 2 || visits["in"] != 1 {
			t.Fatalf("%d unrelated buckets: visited out=%d in=%d, want 2 and 1", others, visits["out"], visits["in"])
		}
		if len(g.OutEdges[2]) != 0 || len(g.OutEdges[3]) != 0 || len(g.InEdges[2]) != 0 {
			t.Fatalf("%d unrelated buckets: rows to memory 1 survived: %v %v %v", others, g.OutEdges[2], g.OutEdges[3], g.InEdges[2])
		}
		if _, ok := g.OutEdges[1]; ok {
			t.Fatalf("memory 1's own out bucket survived")
		}
		if len(g.OutEdges[100]) != 1 || len(g.InEdges[101]) != 1 {
			t.Fatalf("unrelated rows were disturbed")
		}
	}
}

// The premise the narrower sweep rests on: a nil row cannot be stored in a
// gob snapshot, so none comes back from disk.
func TestGobRefusesNilEdgeRows(t *testing.T) {
	var buf bytes.Buffer
	err := gob.NewEncoder(&buf).Encode(map[int64][]*Edge{1: {nil}})
	if err == nil {
		t.Fatal("gob encoded a nil edge row; deleteMemoryEdges must then sweep nil rows globally")
	}
}
