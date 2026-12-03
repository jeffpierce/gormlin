//go:build !palacescale

package palace

// corpusinc_review2_world_test.go - corpusinc_review attempt 2
// (gormlin_bugs:580): the second reviewer's own random world for the derived
// recall corpus on e67925315, written apart from attempt 1's
// corpusinc_review_world_test.go (only its fake embedder is shared). It aims
// at the weak-pointer mark: the collector runs after EVERY write, and some
// writes rewrite one memory several times in a row, so a memory's marked
// record is freed and a new record of the same id can land at the very same
// address before the next derivation. Each check records every record's
// address and content per database; the next check counts the same-id
// records found at their recorded address with other content (the case a
// pointer-address comparison would call unchanged). Every check then runs all
// six archive x authority modes on each database alone and on both together,
// the long-lived service's recalls concurrently (several ask for one key at
// once: single-flight), and compares every page and every retained corpus
// with a brand-new service's full rebuild over the same ViewSet.

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

var cr2Vocab = []string{"nebula", "Nebula", "ANDROMEDA", "orbit", "orbit-path", "perihelion", "comet", "halley", "lunar_eclipse",
	"sol", "Sol", "apollo:11", "sky:42", "ISS-7", "NGC-224", "src/sky/orbit.go", `D:\star\maps.txt`, "deadbeefcafe", "c0ffee1",
	"v3.4.5", "v0.9.0-beta.2", "M31", "x.y.z", "Kepler_Law", "parsec", "light-year", "the", "and", "of", "zenith", "ÆTHER", "äther"}

var cr2DBs = []string{"dex", "atlas"}

type cr2Link struct {
	from, to int64
	relation RelationType
}

type cr2Seen struct {
	addr uintptr
	fp   string
}

// cr2Decisions counts the corpus decisions (by message and cause) and every
// WARN or ERROR line the long-lived service writes.
type cr2Decisions struct {
	mu     sync.Mutex
	counts map[string]int
	warns  []string
}

type cr2Handler struct{ d *cr2Decisions }

func (h cr2Handler) Enabled(context.Context, slog.Level) bool { return true }
func (h cr2Handler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h cr2Handler) WithGroup(string) slog.Handler            { return h }
func (h cr2Handler) Handle(_ context.Context, r slog.Record) error {
	cause := ""
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "cause" {
			cause = a.Value.String()
		}
		return true
	})
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	if strings.HasPrefix(r.Message, "recall corpus") {
		h.d.counts[fmt.Sprintf("%s %q cause=%s", r.Level, r.Message, cause)]++
	}
	if r.Level >= slog.LevelWarn {
		h.d.warns = append(h.d.warns, fmt.Sprintf("%s %q cause=%s", r.Level, r.Message, cause))
	}
	return nil
}

type cr2World struct {
	t      *testing.T
	ctx    context.Context
	dir    string
	store  *Store
	emb    *crEmbedder
	r      *rand.Rand
	svc    *RecallService
	dec    *cr2Decisions
	ids    map[string][]int64
	links  map[string][]cr2Link
	n      int
	rev    uint64
	model  string
	marked map[string]map[int64]cr2Seen
	stats  map[string]int
}

func newCR2World(t *testing.T, seed uint64, floor int) *cr2World {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "dex", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	w := &cr2World{t: t, ctx: ctx, dir: dir, store: store, emb: newCREmbedder(t), r: rand.New(rand.NewPCG(seed, 0xa11ce5eed)),
		dec: &cr2Decisions{counts: map[string]int{}}, ids: map[string][]int64{}, links: map[string][]cr2Link{}, rev: 1,
		model: "cr-embed:latest", marked: map[string]map[int64]cr2Seen{}, stats: map[string]int{}}
	w.configure()
	authority := NewAuthorityProjection(store, slog.New(slog.DiscardHandler))
	w.svc = NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, slog.New(cr2Handler{d: w.dec}))
	w.svc.deltaFloor = floor
	return w
}

func (w *cr2World) configure() {
	w.store.ConfigureEmbedding(EmbeddingConfig{Revision: w.rev, OllamaURL: w.emb.server.URL, Model: w.model, TimeoutSeconds: 10})
}

func (w *cr2World) word() string { return cr2Vocab[w.r.IntN(len(cr2Vocab))] }

func (w *cr2World) text(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = w.word()
	}
	return strings.Join(parts, " ")
}

func (w *cr2World) labels(most int) []string {
	var out []string
	for range w.r.IntN(most + 1) {
		out = append(out, w.word())
	}
	return out
}

// cr2Fingerprint is what a record says: two records with one fingerprint
// are interchangeable for every corpus answer.
func cr2Fingerprint(m *Memory) string {
	return fmt.Sprintf("%q|%q|%q|%q|%v|%v|%d|%v", m.Subject, m.Content, m.Keywords, m.Tags, m.IsArchived, m.UpdatedAt.UnixNano(),
		len(m.Vector), m.Vector)
}

// probe counts same-id records at their address from the last check with
// other content: freed and reused while marked.
func (w *cr2World) probe(views ViewSet) {
	for _, db := range cr2DBs {
		view, _ := views.View(db)
		snap := viewEngine(view)
		if snap == nil {
			continue
		}
		seen := map[int64]cr2Seen{}
		owner := map[uintptr]int64{}
		for id, was := range w.marked[db] {
			owner[was.addr] = id
		}
		for id, m := range snap.Memories {
			if other, ok := owner[uintptr(unsafe.Pointer(m))]; ok && other != id {
				w.stats["reuse_other_id"]++ // a freed marked record's address, now another memory's
			}
			now := cr2Seen{addr: uintptr(unsafe.Pointer(m)), fp: cr2Fingerprint(m)}
			if was, ok := w.marked[db][id]; ok {
				switch {
				case was.addr == now.addr && was.fp != now.fp:
					w.stats["aba_same_id_new_content"]++
				case was.addr != now.addr && was.fp != now.fp:
					w.stats["changed_new_address"]++
				}
			}
			seen[id] = now
		}
		w.marked[db] = seen
	}
}

func (w *cr2World) run(writes int) {
	for i := 0; i < writes; i++ {
		stage := fmt.Sprintf("write %d: %s", i, w.write())
		runtime.GC() // free every record no engine holds any more
		if w.r.IntN(3) == 0 || i == writes-1 {
			w.check(stage)
		}
		if w.t.Failed() {
			return
		}
	}
}
