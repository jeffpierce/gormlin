package palace

// recall_corpus_shared.go — Gormlin-native. The automatic whiff's corpus
// reuse ACROSS turns.
//
// A whiff runs before every message, and until this file every one of them
// rebuilt each routed database's field statistics and exact-anchor index from
// scratch: over the 6-database prime profile that was 97% of the whiff's CPU
// time (tools/whiffeval -cpuprofile, 2026-12-01: buildRecallCorpus 28.8 s of
// 29.6 s across 53 turns, AnchorIndex.Rebuild's regexes alone 20.7 s). The
// corpus reads nothing but one Generation (recall_corpus.go), and a Generation
// never changes once published, so a corpus built for it answers for it
// forever. The service therefore keeps, for every operation that opted into
// reuse (withRecallCorpusCache: the whiff), the LATEST corpus per database and
// selection: a new Generation replaces it, and the slot count is bounded.
// Explicit recall does not opt in and builds its corpus fresh, as before.
// Nothing here changes what any query returns; it only stops paying twice.

import (
	"sync"
	"time"
)

// recallCorpusSharedMaxSlots bounds the retained corpora. One slot is one
// database under one archive/intent/cohort selection, so an ordinary process
// uses one per routed database; the bound only stops a pathological mix of
// selections from growing without end.
const recallCorpusSharedMaxSlots = 64

type recallCorpusSlot struct {
	database string
	archive  string
	intent   AuthorityIntent
	cohort   VectorCohort
	revision uint64
}

type recallCorpusHeld struct {
	key     recallCorpusKey
	corpus  *recallCorpus
	bytes   int64
	builtAt time.Time
	buildMS int64
}

// recallCorpusShared is the service's retained corpora. The zero value is
// ready to use.
type recallCorpusShared struct {
	mu    sync.Mutex
	slots map[recallCorpusSlot]recallCorpusHeld
}

func recallCorpusSlotOf(key recallCorpusKey) recallCorpusSlot {
	return recallCorpusSlot{database: key.database, archive: key.archive, intent: key.intent,
		cohort: key.cohort, revision: key.revision}
}

// get returns the retained corpus for exactly this key (Generation included),
// or nil.
func (c *recallCorpusShared) get(key recallCorpusKey) *recallCorpus {
	c.mu.Lock()
	defer c.mu.Unlock()
	held, ok := c.slots[recallCorpusSlotOf(key)]
	if !ok || held.key != key {
		return nil
	}
	return held.corpus
}

// put retains corpus as its slot's latest, replacing an older Generation, and
// reports whether it replaced one. At the slot bound the oldest slot goes.
func (c *recallCorpusShared) put(key recallCorpusKey, corpus *recallCorpus, build time.Duration) (replaced bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slots == nil {
		c.slots = map[recallCorpusSlot]recallCorpusHeld{}
	}
	slot := recallCorpusSlotOf(key)
	previous, had := c.slots[slot]
	if had && previous.key.sequence > key.sequence {
		return false // a slower build of an older Generation never replaces a newer one
	}
	if !had && len(c.slots) >= recallCorpusSharedMaxSlots {
		var oldest recallCorpusSlot
		first := true
		for s, h := range c.slots {
			if first || h.builtAt.Before(c.slots[oldest].builtAt) {
				oldest, first = s, false
			}
		}
		delete(c.slots, oldest)
	}
	c.slots[slot] = recallCorpusHeld{key: key, corpus: corpus, bytes: recallCorpusBytes(corpus),
		builtAt: time.Now(), buildMS: build.Milliseconds()}
	return had && previous.key != key
}

// footprint totals what is retained for one database.
func (c *recallCorpusShared) footprint(database string) ProjectionFootprint {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := ProjectionFootprint{ProjectionName: recallProjectionName, State: ProjectionEmpty}
	for slot, held := range c.slots {
		if slot.database != database {
			continue
		}
		out.State = ProjectionReady
		out.Entries += len(held.corpus.pool)
		out.ApproxBytes += held.bytes
		if held.key.sequence >= out.Built.Sequence {
			out.Built = Generation{Database: database, Sequence: held.key.sequence, Digest: held.key.digest}
			out.BuiltAt = held.builtAt.UTC().Format(time.RFC3339Nano)
			out.RebuildMillis = held.buildMS
		}
	}
	return out
}

// recallCorpusBytes is this file's own estimate of a corpus's size: the pooled
// memories' text, which dominates the statistics and the index built from it.
func recallCorpusBytes(corpus *recallCorpus) int64 {
	var n int64
	for _, memory := range corpus.pool {
		n += int64(len(memory.Subject) + len(memory.Content) + 64)
	}
	return n
}
