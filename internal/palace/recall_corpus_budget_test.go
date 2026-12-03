package palace

import (
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"
)

// budgetCorpus is a corpus whose pool holds n memories of textBytes of fresh
// text each, so its measured size is known and its heap is its own.
func budgetCorpus(n, textBytes int) *recallCorpus {
	pool := make(map[int64]Memory, n)
	for i := 0; i < n; i++ {
		pool[int64(i+1)] = Memory{ID: int64(i + 1), Content: strings.Repeat(string(rune('a'+i%26)), textBytes)}
	}
	return &recallCorpus{pool: pool}
}

func budgetKey(database string, revision uint64) recallCorpusKey {
	return recallCorpusKey{database: database, sequence: 1, digest: "d", archive: "active", revision: revision,
		filter: RecallPoolFilter{Archive: "active"}}
}

// TestRecallCorpusBudgetBoundsRetainedBytes: past the byte budget the least
// recently used corpora go (one DEBUG each), a recently read one stays, an
// older configuration revision of the same selection goes on put, a corpus
// bigger than the budget is kept alone, and evicting corpora still in use is
// one WARN for the streak.
func TestRecallCorpusBudgetBoundsRetainedBytes(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	one := measureRecallCorpus(budgetCorpus(200, 4096)).owned
	shared := &recallCorpusShared{budget: 3 * one}
	for i := 0; i < 6; i++ {
		_, _, retained := shared.put(budgetKey(fmt.Sprintf("db%d", i), 1), budgetCorpus(200, 4096), time.Millisecond, log)
		if retained > 3*one {
			t.Fatalf("after put %d the retained bytes %d pass the budget %d", i, retained, 3*one)
		}
		if shared.get(budgetKey("db0", 1)) == nil {
			t.Fatalf("db0, read before every put, was evicted at put %d", i)
		}
	}
	if shared.get(budgetKey("db1", 1)) != nil || shared.get(budgetKey("db5", 1)) == nil {
		t.Fatal("the budget did not evict the least recently used corpus first")
	}
	if n := strings.Count(logs.String(), "cause=byte_budget"); n != 3 {
		t.Fatalf("want one DEBUG per budget eviction (3), got %d:\n%s", n, logs.String())
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "evictions_in_use=3") {
		t.Fatalf("evicting corpora still in use was not one WARN on the 3rd:\n%s", logs.String())
	}

	shared.put(budgetKey("db5", 2), budgetCorpus(10, 64), time.Millisecond, log)
	if shared.get(budgetKey("db5", 1)) != nil || !strings.Contains(logs.String(), "cause=older_config_revision") {
		t.Fatal("a newer configuration revision did not evict the older one")
	}
	_, _, retained := shared.put(budgetKey("huge", 1), budgetCorpus(1000, 4096), time.Millisecond, log)
	if shared.get(budgetKey("huge", 1)) == nil || retained != measureRecallCorpus(budgetCorpus(1000, 4096)).owned {
		t.Fatalf("a corpus bigger than the budget was not kept alone (retained %d)", retained)
	}
}

// TestRecallCorpusBudgetBoundsTheHeap: 24 corpora of about 1 MB each put
// under a 4 MB budget leave the heap within the budget plus one corpus, not
// 24 MB larger.
func TestRecallCorpusBudgetBoundsTheHeap(t *testing.T) {
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	one := measureRecallCorpus(budgetCorpus(256, 4096)).owned
	shared := &recallCorpusShared{budget: 4 * one}
	before := heap()
	for i := 0; i < 24; i++ {
		shared.put(budgetKey(fmt.Sprintf("db%d", i), 1), budgetCorpus(256, 4096), time.Millisecond, nil)
	}
	grown := int64(heap()) - int64(before)
	if limit := 5*one + 2<<20; grown > limit {
		t.Fatalf("24 corpora of %d bytes under a %d byte budget grew the heap by %d (limit %d)", one, 4*one, grown, limit)
	}
	t.Logf("corpus %d bytes, budget %d, heap grew %d after 24 puts (%d without a budget)", one, 4*one, grown, 24*one)
	runtime.KeepAlive(shared)
}
