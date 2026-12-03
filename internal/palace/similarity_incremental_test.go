package palace

// similarity_incremental_test.go — regression support for Option C (Jeff
// 2026-12-01 12:45 PT): the similarity projection is kept current per write
// (no full rebuild after an edit, archive or supersession), archived and
// superseded memories never enter the candidate set, and a policy change is
// the one thing that rebuilds. Real temporary Store; vectors written through
// the same snapshot path EmbedMemory uses.

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type simcLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *simcLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *simcLogBuffer) count(substr string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), substr)
}

type simcFixture struct {
	store      *Store
	projection *SimilarityProjection
	service    *SimilarityService
	logs       *simcLogBuffer
	policy     SimilarityPolicy
	revision   uint64
}

func newSimcFixture(t *testing.T, dims int) *simcFixture {
	t.Helper()
	f := &simcFixture{logs: &simcLogBuffer{}, policy: SimilarityPolicy{Threshold: 0.65, TopK: 10}, revision: 1}
	log := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.store = similarityTestOpenStore(t)
	var mu sync.Mutex
	f.projection = NewSimilarityProjection(f.store, func(context.Context) (SimilarityPolicy, uint64, error) {
		mu.Lock()
		defer mu.Unlock()
		return f.policy, f.revision, nil
	}, similarityTestCohortReader(dims), log)
	f.service = NewSimilarityService(f.store, f.projection)
	return f
}

// plane returns a unit vector in the (a, b) coordinate plane at cosine c to axis a.
func simcPlane(dims, a, b int, c float64) []float32 {
	v := make([]float32, dims)
	v[a], v[b] = float32(c), float32(math.Sqrt(1-c*c))
	return v
}

func (f *simcFixture) add(t *testing.T, subject string, vector []float32) int64 {
	t.Helper()
	id := similarityTestSaveMemory(t, f.store, "main", "save-"+subject, subject)
	similarityTestSetVector(t, f.store, "main", id, vector)
	return id
}

func (f *simcFixture) archive(t *testing.T, id int64) {
	t.Helper()
	m, err := f.store.Get(context.Background(), "main", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Set(context.Background(), "main", seam.PalaceMemory{ID: id, MemoryType: m.MemoryType,
		Subject: m.Subject, Content: m.Content, Archived: true}); err != nil {
		t.Fatal(err)
	}
}

func (f *simcFixture) neighbors(t *testing.T, id int64, minScore float64) seam.PalaceSimilarityNeighborsReply {
	t.Helper()
	reply, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: id, Limit: 50, MinScore: minScore, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatalf("neighbors %d: %v", id, err)
	}
	return reply
}

func (f *simcFixture) lists(t *testing.T) map[int64][]SimilarityRecord {
	t.Helper()
	f.projection.mu.Lock()
	defer f.projection.mu.Unlock()
	b := f.projection.built["main"]
	if b == nil || b.corpus == nil {
		t.Fatal("no in-memory similarity state")
	}
	return b.neighbors
}

func simcTargets(reply seam.PalaceSimilarityNeighborsReply) map[int64]bool {
	out := map[int64]bool{}
	for _, r := range reply.Records {
		out[r.TargetID] = true
	}
	return out
}

func simcListed(lists map[int64][]SimilarityRecord, id int64) bool {
	if len(lists[id]) > 0 {
		return true
	}
	for _, records := range lists {
		for _, r := range records {
			if r.Target == id {
				return true
			}
		}
	}
	return false
}

// Prime 12:51 PT, observed live: archived near-duplicates took top-K slots and
// were filtered only on the way out (one record, rank 10). 9 archived
// near-duplicates + 12 live neighbors must give 10 live neighbors ranked 1..10.
func TestSimilarityArchivedNeverTakeTopKSlots(t *testing.T) {
	f := newSimcFixture(t, 4)
	source := f.add(t, "source", simcPlane(4, 0, 1, 1))
	archived := map[int64]bool{}
	for i := 0; i < 9; i++ {
		id := f.add(t, "dup"+string(rune('a'+i)), simcPlane(4, 0, 2, 0.99-float64(i)*0.004))
		f.archive(t, id)
		archived[id] = true
	}
	for i := 0; i < 12; i++ {
		f.add(t, "live"+string(rune('a'+i)), simcPlane(4, 0, 3, 0.92-float64(i)*0.02))
	}
	reply := f.neighbors(t, source, 0)
	if len(reply.Records) != 10 {
		t.Fatalf("records = %d, want 10 live neighbors: %+v", len(reply.Records), reply.Records)
	}
	for i, r := range reply.Records {
		if archived[r.TargetID] || r.Rank != i+1 {
			t.Fatalf("record %d = %+v: archived target or rank not %d", i, r, i+1)
		}
	}
	for id := range archived {
		if simcListed(f.lists(t), id) {
			t.Fatalf("archived memory %d is in a neighbor list", id)
		}
	}
}

// An edit moves a memory between clusters: its own list, the lists it leaves
// and the lists it enters change with no full rebuild; then an archive removes
// a memory from every list, also incrementally, landed by the write hook alone.
func TestSimilarityEditAndArchiveUpdateIncrementally(t *testing.T) {
	f := newSimcFixture(t, 4)
	var a, b []int64
	for i := 0; i < 4; i++ {
		a = append(a, f.add(t, "a"+string(rune('0'+i)), simcPlane(4, 0, 1, 0.95-float64(i)*0.05)))
		b = append(b, f.add(t, "b"+string(rune('0'+i)), simcPlane(4, 2, 3, 0.95-float64(i)*0.05)))
	}
	moved := f.add(t, "moved", simcPlane(4, 0, 1, 0.9))
	if !simcTargets(f.neighbors(t, a[0], 0))[moved] {
		t.Fatal("before the edit, a0 does not list the moved memory")
	}
	built := f.neighbors(t, moved, 0).BuiltAt
	fullBefore := f.logs.count(`"rebuild_cause"`)

	similarityTestSetVector(t, f.store, "main", moved, simcPlane(4, 2, 3, 0.9))
	after := f.neighbors(t, moved, 0)
	if got := simcTargets(after); !got[b[0]] || got[a[0]] {
		t.Fatalf("moved memory's neighbors after the edit = %v, want cluster b only", got)
	}
	if simcTargets(f.neighbors(t, a[0], 0))[moved] || !simcTargets(f.neighbors(t, b[0], 0))[moved] {
		t.Fatal("the lists the moved memory left and entered did not change")
	}
	if after.BuiltAt != built || f.logs.count(`"rebuild_cause"`) != fullBefore {
		t.Fatalf("an edit ran a full rebuild (built_at %s -> %s)", built, after.BuiltAt)
	}
	if f.logs.count(`"operation":"projection_incremental"`) == 0 || f.logs.count(`"neighbors_added"`) == 0 {
		t.Fatal("no per-write incremental receipt was logged")
	}

	// Archive b[1] and let the write hook land it, with no read in between.
	f.archive(t, b[1])
	deadline := time.Now().Add(5 * time.Second)
	for simcListed(f.lists(t), b[1]) {
		if time.Now().After(deadline) {
			t.Fatal("the write hook never removed the archived memory from the neighbor lists")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if simcTargets(f.neighbors(t, b[0], 0))[b[1]] || f.logs.count(`"rebuild_cause"`) != fullBefore {
		t.Fatal("archived memory still a neighbor, or the archive ran a full rebuild")
	}
}

// Superseded (target of an active supersedes claim) leaves every list.
func TestSimilaritySupersededLeavesEveryList(t *testing.T) {
	f := newSimcFixture(t, 4)
	older := f.add(t, "older", simcPlane(4, 0, 1, 0.94))
	newer := f.add(t, "newer", simcPlane(4, 0, 1, 0.93))
	other := f.add(t, "other", simcPlane(4, 0, 1, 0.99))
	if !simcTargets(f.neighbors(t, other, 0))[older] {
		t.Fatal("before supersession, older is not a neighbor")
	}
	strength := 1.0
	if _, err := f.store.MutateGraph(context.Background(), seam.PalaceGraphMutation{CommandID: "sup", Database: "main",
		Action: seam.PalaceGraphLink, SourceID: newer, TargetID: older, RelationType: RelationSupersedes, Strength: &strength}); err != nil {
		t.Fatal(err)
	}
	if simcTargets(f.neighbors(t, other, 0))[older] || simcListed(f.lists(t), older) {
		t.Fatal("a superseded memory is still in a neighbor list")
	}
}

// A threshold raise re-derives the lists from the kept raw ones (no pair is
// scored); a threshold drop is one full build under the new policy.
func TestSimilarityThresholdChangeRebuildsFully(t *testing.T) {
	f := newSimcFixture(t, 4)
	source := f.add(t, "s", simcPlane(4, 0, 1, 1))
	near := f.add(t, "near", simcPlane(4, 0, 1, 0.97))
	mid := f.add(t, "mid", simcPlane(4, 0, 1, 0.8))
	if got := simcTargets(f.neighbors(t, source, 0)); !got[near] || !got[mid] {
		t.Fatalf("before the edit neighbors = %v", got)
	}
	full := f.logs.count(`"rebuild_cause"`)
	f.policy.Threshold, f.revision = 0.9, 2
	got := f.neighbors(t, source, 0)
	if !simcTargets(got)[near] || simcTargets(got)[mid] || got.Policy.Threshold != 0.9 {
		t.Fatalf("after threshold 0.9 neighbors = %+v", got.Records)
	}
	if f.logs.count(`"rebuild_cause"`) != full || f.logs.count(`"mode":"policy_rederived"`) != 1 {
		t.Fatal("a threshold raise was not one re-derivation without a full rebuild")
	}
	f.policy.Threshold, f.revision = 0.7, 3
	if got := simcTargets(f.neighbors(t, source, 0)); !got[near] || !got[mid] {
		t.Fatalf("after threshold 0.7 neighbors = %v, want near and mid", got)
	}
	// The drop needs lists the 0.9 state no longer holds: a background job
	// either builds or adopts the saved copy of the 0.65 build, which holds them.
	if f.logs.count(`"rebuild_cause":"policy_widened"`) == 0 && f.logs.count(`"outcome":"saved_exact"`) != 1 {
		t.Fatal("a threshold drop was neither a full build nor the saved wider copy")
	}
	f.policy.Threshold, f.revision = 0.9, 4
	// Contract item 5: an explicit lower min_score explores below the policy.
	explore := f.neighbors(t, source, 0.5)
	if !explore.Exploration || !simcTargets(explore)[mid] {
		t.Fatalf("min_score 0.5 under threshold 0.9 = %+v, want an exploration reply including mid", explore)
	}
	if got.Records[0].Band != "duplicate" {
		t.Fatalf("score %.3f band = %q, want duplicate", got.Records[0].Score, got.Records[0].Band)
	}
}
