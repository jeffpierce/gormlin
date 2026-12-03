package palace

// engine_cow.go - a commit copies only the maps it writes (gormlin_bugs:581).
//
// cloneSnapshot (answer_import_snapshot.go) copies every top-level map and
// every index run's targets. At 30k memories that was ~14 MB and ~1.9 ms per
// commit whatever the commit changed, three times per memory during an index
// run. The hot paths build their candidate with Store.shareLocked instead: a
// new engine whose maps are all still its base's (the published engine, never
// written, engine_published.go). A commit asks the engineCOW for each map
// before it writes it; that copies the map once and leaves every other map
// shared, so nothing ever writes a map it has not copied. Index runs go one
// level further: indexRuns copies the run map with every run's Targets and
// Issues still shared, and run(id) copies just that run's two maps. Edge
// slices stay clipped (clippedEdgeIndex), so an append never writes into an
// array base still reads.
//
// The paths that rewrite the whole snapshot anyway (agent bundle and retire,
// maintenance and citation repair, boot recovery) keep cloneSnapshot; answer
// import builds its candidate with shareLocked too (answer_import.go). One
// DEBUG "palace commit copy" line per published commit names the maps copied
// and commit_copy_ms.

import (
	"context"
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"time"
)

// engineCOW is one commit's candidate (next) built copy-on-write from base.
type engineCOW struct {
	next, base   *snapshotData
	op, database string
	copied       []string      // maps copied, in order
	entries      int           // entries those copies held
	took         time.Duration // time spent copying
}

// shareSnapshot is base with every map shared; nothing is copied yet.
func shareSnapshot(base *snapshotData) *engineCOW {
	if base == nil {
		return &engineCOW{next: cloneSnapshot(nil), base: &snapshotData{}}
	}
	next := *base
	ensureSnapshotMaps(&next)
	return &engineCOW{next: &next, base: base}
}

// shareLocked is shareSnapshot for a commit op on database under s.mu; the
// copy is logged when the engine it builds is published.
func (s *Store) shareLocked(op, database string, base *snapshotData) *engineCOW {
	c := shareSnapshot(base)
	c.op, c.database = op, database
	s.draft = c
	if cowVerify != nil {
		cowVerify(c, false)
	}
	return c
}

// cowVerify, when set, sees each copy-on-write commit when its candidate is
// shared from base and again when that candidate is published. The package's
// tests set it (engine_cow_verify_test.go) to check that base, the engine
// every reader still holds, was not written in between; nil in the product.
var cowVerify func(c *engineCOW, published bool)

// sameMap reports whether a and b are one map (the candidate's map is still
// base's).
func sameMap[M ~map[K]V, K comparable, V any](a, b M) bool {
	return a != nil && b != nil && reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}

// ownMap gives the candidate its own copy of *field when it is still base's.
func ownMap[M ~map[K]V, K comparable, V any](c *engineCOW, name string, field *M, base M) M {
	if sameMap(*field, base) {
		started := time.Now()
		*field = maps.Clone(*field)
		c.note(name, len(*field), started)
	}
	return *field
}

func (c *engineCOW) note(name string, entries int, started time.Time) {
	c.copied = append(c.copied, name)
	c.entries += entries
	c.took += time.Since(started)
}

func (c *engineCOW) memories() map[int64]*Memory {
	return ownMap(c, "memories", &c.next.Memories, c.base.Memories)
}

func (c *engineCOW) autoEmbeds() map[int64]autoEmbedJob {
	return ownMap(c, "auto_embeds", &c.next.AutoEmbeds, c.base.AutoEmbeds)
}

func (c *engineCOW) receipts() map[string]semanticEmbeddingReceipt {
	return ownMap(c, "embedding_receipts", &c.next.EmbeddingReceipts, c.base.EmbeddingReceipts)
}

// edges gives the candidate its own OutEdges and InEdges, each slice clipped
// so an append reallocates instead of writing into base's array.
func (c *engineCOW) edges() {
	if sameMap(c.next.OutEdges, c.base.OutEdges) {
		started := time.Now()
		c.next.OutEdges = clippedEdgeIndex(c.next.OutEdges)
		c.note("out_edges", len(c.next.OutEdges), started)
	}
	if sameMap(c.next.InEdges, c.base.InEdges) {
		started := time.Now()
		c.next.InEdges = clippedEdgeIndex(c.next.InEdges)
		c.note("in_edges", len(c.next.InEdges), started)
	}
}

// indexRuns gives the candidate its own run map. Each run in it still shares
// its Targets and Issues with base: a caller may replace a run's fields, and
// takes run(id) before it writes that run's targets or issues.
func (c *engineCOW) indexRuns() map[string]indexRun {
	return ownMap(c, "index_runs", &c.next.IndexRuns, c.base.IndexRuns)
}

// run returns the candidate's run id with its own Targets and Issues (copied
// from base's once) and stores it back, so the caller may write them.
func (c *engineCOW) run(id string) (indexRun, bool) {
	runs := c.indexRuns()
	run, ok := runs[id]
	if !ok {
		return indexRun{}, false
	}
	old := c.base.IndexRuns[id]
	if run.Targets == nil || run.Issues == nil || sameMap(run.Targets, old.Targets) || sameMap(run.Issues, old.Issues) {
		started := time.Now()
		run = cloneRunMaps(run)
		runs[id] = run
		c.note("run_targets", len(run.Targets)+len(run.Issues), started)
	}
	return run, true
}

// cloneRunMaps is run with its own copies of Targets and Issues (never nil).
func cloneRunMaps(run indexRun) indexRun {
	run.Targets, run.Issues = maps.Clone(run.Targets), maps.Clone(run.Issues)
	if run.Targets == nil {
		run.Targets = map[int64]indexTarget{}
	}
	if run.Issues == nil {
		run.Issues = map[int64]indexIssue{}
	}
	return run
}

// publishedCOWLocked logs the in-flight commit's copy once the engine it built
// is published (publishLocked), and forgets it either way.
func (s *Store) publishedCOWLocked(p *publishedEngine) {
	c := s.draft
	if c == nil || p == nil || c.next != p.snap {
		return
	}
	s.draft = nil
	if cowVerify != nil {
		cowVerify(c, true)
	}
	if s.log == nil || !s.log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	copied := strings.Join(c.copied, ",")
	if copied == "" {
		copied = "none"
	}
	s.log.Debug("palace commit copy", "module", "palace", "operation", c.op, "database", c.database,
		"wal_sequence", p.snap.AppliedWALSequence, "maps_copied", copied, "entries_copied", c.entries,
		"commit_copy_ms", float64(c.took.Microseconds())/1000, "memories", len(p.snap.Memories),
		"effect", "every map not named is shared with the engine this commit replaced")
}
