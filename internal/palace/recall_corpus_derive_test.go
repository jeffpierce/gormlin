//go:build !palacescale

package palace

// recall_corpus_derive_test.go — the derived recall corpus answers exactly as
// a full rebuild (gormlin_bugs:580). Each seed runs a random sequence of real
// Store writes (save, edit, rewrite with the same text, archive, unarchive,
// delete, copy_forward, embed, graph link and unlink, an off-lock checkpoint)
// and after every write compares, in every archive mode and authority
// intent, a long-lived service's retained corpus (derived from the
// generation before, or reused, or rebuilt by a fallback) with a full build
// over the same View, and both services' pages for two queries over the same
// ViewSet. Every third seed lowers the delta floor so the delta_too_large and
// overlay_limit fallbacks run too. GORMLIN_PALACE_DERIVE_SEEDS=n runs n seeds.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var deriveWords = []string{"bulbasaur", "ivysaur", "venusaur", "grass", "poison", "kanto", "seed", "pokemon", "starter",
	"evolves", "fire", "water", "johto", "route", "berry", "palace", "recall", "corpus", "delta", "anchor",
	"v1.2.3", "internal/palace/recall.go", "gormlin_bugs:580", "GORM-42", "a78056d30", "FieldStats", `"lock timeout"`, "jeff:228"}

var deriveModes = []seam.RecallOptions{{Archive: "active", AuthorityIntent: "current"}, {Archive: "all", AuthorityIntent: "current"},
	{Archive: "archived", AuthorityIntent: "current"}, {Archive: "active", AuthorityIntent: "historical"},
	{Archive: "all", AuthorityIntent: "historical"}, {Archive: "archived", AuthorityIntent: "historical"}}

func deriveText(r *rand.Rand, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = deriveWords[r.IntN(len(deriveWords))]
	}
	return strings.Join(parts, " ")
}

func TestRecallCorpusDerivedAnswersLikeARebuildOverRandomWrites(t *testing.T) {
	seeds, steps := 18, 28
	if n, err := strconv.Atoi(os.Getenv("GORMLIN_PALACE_DERIVE_SEEDS")); err == nil && n > 0 {
		seeds = n // more seeds on demand; the default keeps go test quick
	}
	totals := map[string]int{}
	for seed := 1; seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed%02d", seed), func(t *testing.T) {
			for k, v := range runDeriveSeed(t, uint64(seed), steps) {
				totals[k] += v
			}
		})
	}
	t.Logf("%d seeds x %d writes x %d modes: %v", seeds, steps, len(deriveModes), totals)
	for _, source := range []string{"derived", "reused", "rebuilt", "cause=delta_too_large", "cause=overlay_limit"} {
		if totals[source] == 0 {
			t.Fatalf("no corpus was %s over every seed: %v", source, totals)
		}
	}
}

type deriveWorld struct {
	t      *testing.T
	ctx    context.Context
	store  *Store
	r      *rand.Rand
	ids    []int64
	links  [][2]int64
	n      int
	logs   *syncBuffer
	derive *RecallService
	fresh  *RecallService
	embed  RecallQueryEmbedder
}

func runDeriveSeed(t *testing.T, seed uint64, steps int) map[string]int {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	store, err := Open(ctx, t.TempDir(), "main", quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	logs := &syncBuffer{}
	authority := NewAuthorityProjection(store, quiet)
	w := &deriveWorld{t: t, ctx: ctx, store: store, r: rand.New(rand.NewPCG(seed, 580)), logs: logs, embed: NewStoreRecallEmbedder(store),
		derive: NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority,
			slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		fresh: NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, quiet)}
	if seed%3 == 0 {
		w.derive.deltaFloor = 2
	}
	for range 12 {
		w.save(0)
	}
	w.check("seeded")
	for step := range steps {
		w.check(fmt.Sprintf("step %d: %s", step, w.write()))
	}
	text := logs.String()
	out := map[string]int{}
	for _, source := range []string{"derived", "reused", "rebuilt"} {
		out[source] = strings.Count(text, `msg="recall corpus `+source+`"`)
	}
	for _, cause := range []string{"delta_too_large", "overlay_limit", "no_retained_corpus"} {
		out["cause="+cause] = strings.Count(text, " cause="+cause) // not the unit's corpus_rebuild_cause
	}
	return out
}

func (w *deriveWorld) mutate(m seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	w.n++
	m.CommandID, m.Database = fmt.Sprintf("derive-%d", w.n), "main"
	return w.store.MutateMemory(w.ctx, m)
}

func (w *deriveWorld) memory(id int64) seam.PalaceMemory {
	view, err := w.store.AcquireView(w.ctx, "main")
	if err != nil {
		w.t.Error(err) // Error, not Fatal: the parallel test writes from another goroutine
		return seam.PalaceMemory{ID: id}
	}
	defer view.Release()
	m, _ := view.Memory(id)
	return seam.PalaceMemory{ID: id, MemoryType: m.MemoryType, Subject: m.Subject, Content: m.Content, Keywords: m.Keywords,
		Tags: m.Tags, Archived: m.IsArchived}
}

// save writes a new memory (id 0) or rewrites id with fresh text.
func (w *deriveWorld) save(id int64) string {
	m := seam.PalaceMemory{ID: id, MemoryType: []string{"note", "fact"}[w.r.IntN(2)], Subject: deriveText(w.r, 1+w.r.IntN(3)),
		Content: deriveText(w.r, 2+w.r.IntN(9)), Keywords: strings.Fields(deriveText(w.r, w.r.IntN(3))),
		Tags: strings.Fields(deriveText(w.r, w.r.IntN(2))), Archived: w.r.IntN(6) == 0}
	receipt, err := w.mutate(seam.PalaceMemoryMutation{Action: "save", Memory: m})
	if err != nil {
		return "save refused: " + err.Error()
	}
	if id == 0 {
		w.ids = append(w.ids, receipt.Memory.ID)
	}
	return fmt.Sprintf("save %d", receipt.Memory.ID)
}

func (w *deriveWorld) pick() int64 { return w.ids[w.r.IntN(len(w.ids))] }

// write runs one random write and names it.
func (w *deriveWorld) write() string {
	strength := 1.0
	relations := []RelationType{RelationSupersedes, RelationDuplicateOf, RelationRelatesTo, RelationAmends, RelationContradicts}
	switch op := w.r.IntN(13); {
	case op < 2 || len(w.ids) < 4:
		return w.save(0)
	case op == 2:
		return w.save(w.pick())
	case op == 3:
		m := w.memory(w.pick())
		fields := strings.Fields(m.Content)
		if len(fields) == 0 {
			return "edit skipped"
		}
		replace := deriveText(w.r, 1+w.r.IntN(2))
		_, err := w.mutate(seam.PalaceMemoryMutation{Action: "edit", Memory: seam.PalaceMemory{ID: m.ID},
			Edits: []seam.PalaceMemoryEdit{{Search: m.Content, Replace: &replace}}})
		return fmt.Sprintf("edit %d (%v)", m.ID, err)
	case op == 4, op == 5:
		m := w.memory(w.pick())
		if op == 4 {
			m.Archived = !m.Archived
		}
		_, err := w.mutate(seam.PalaceMemoryMutation{Action: "save", Memory: m})
		return fmt.Sprintf("rewrite %d archived=%v (%v)", m.ID, m.Archived, err)
	case op == 6:
		at := w.r.IntN(len(w.ids))
		id := w.ids[at]
		w.ids = append(w.ids[:at], w.ids[at+1:]...)
		_, err := w.mutate(seam.PalaceMemoryMutation{Action: "delete", Memory: seam.PalaceMemory{ID: id}})
		return fmt.Sprintf("delete %d (%v)", id, err)
	case op == 7:
		id := w.pick()
		receipt, err := w.mutate(seam.PalaceMemoryMutation{Action: "copy_forward", Memory: seam.PalaceMemory{ID: id}})
		if err == nil {
			w.ids = append(w.ids, receipt.Memory.ID)
		}
		return fmt.Sprintf("copy_forward %d (%v)", id, err)
	case op == 8:
		w.n++
		id := w.pick()
		_, err := w.store.EmbedMemory(w.ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("derive-embed-%d", w.n), Database: "main", MemoryID: id})
		return fmt.Sprintf("embed %d (%v)", id, err)
	case op == 9:
		w.n++
		a, b := w.pick(), w.pick()
		relation := relations[w.r.IntN(len(relations))]
		_, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("derive-link-%d", w.n), Database: "main",
			Action: "link", SourceID: a, TargetID: b, RelationType: string(relation), Strength: &strength})
		if err == nil {
			w.links = append(w.links, [2]int64{a, b})
		}
		return fmt.Sprintf("link %d %s %d (%v)", a, relation, b, err)
	case op == 10 && len(w.links) > 0:
		w.n++
		link := w.links[w.r.IntN(len(w.links))]
		var errs []string
		for _, relation := range relations {
			if _, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("derive-unlink-%d-%s", w.n, relation),
				Database: "main", Action: "unlink", SourceID: link[0], TargetID: link[1], RelationType: string(relation)}); err != nil {
				errs = append(errs, string(relation))
			}
		}
		return fmt.Sprintf("unlink %d->%d (refused: %v)", link[0], link[1], errs)
	case op == 11:
		var burst []string
		for range 4 {
			burst = append(burst, w.save(w.pick()))
		}
		return "burst: " + strings.Join(burst, ", ")
	default:
		if err := w.store.checkpointOffLock("main", "derive_test"); err != nil {
			w.t.Errorf("checkpoint: %v", err)
		}
		return "checkpoint"
	}
}

// check compares, in every mode, the long-lived service's corpus and pages
// with a full build's over one ViewSet.
func (w *deriveWorld) check(stage string) {
	t := w.t
	t.Helper()
	views, err := w.store.AcquireViews(w.ctx, []string{"main"})
	if err != nil {
		t.Fatal(err)
	}
	defer views.Release()
	view, _ := views.View("main")
	queries := []string{deriveText(w.r, 1+w.r.IntN(3)), deriveText(w.r, 2)}
	for _, mode := range deriveModes {
		for _, query := range queries {
			opts := mode
			opts.Query, opts.Limit = query, 10
			vector, profile, err := w.embed.EmbedRecallQuery(w.ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			got, err1 := w.derive.recallOnViews(w.ctx, views, []string{"main"}, opts, vector, profile)
			want, err2 := w.fresh.recallOnViews(w.ctx, views, []string{"main"}, opts, vector, profile)
			if err1 != nil || err2 != nil {
				t.Fatalf("%s: recall %+v: %v / %v", stage, mode, err1, err2)
			}
			if g, wt := pageImage(got), pageImage(want); g != wt {
				t.Fatalf("%s: mode %+v query %q answered differently from a rebuild:\n got %s\nwant %s\n%s", stage, mode, query, g, wt, tail(w.logs.String(), 2000))
			}
			normalized, err := recallNormalize(opts)
			if err != nil {
				t.Fatal(err)
			}
			held := w.derive.corpora.get(recallCorpusKeyFor(view, normalized, profile))
			built, err := w.fresh.buildRecallCorpus(w.ctx, view, normalized, profile, slog.New(slog.DiscardHandler))
			if err != nil || held == nil {
				t.Fatalf("%s: mode %+v: retained corpus %v, rebuild error %v", stage, mode, held != nil, err)
			}
			if diff := corpusDiff(held, built); diff != "" {
				t.Fatalf("%s: mode %+v: the retained corpus differs from a rebuild: %s\n%s", stage, mode, diff, tail(w.logs.String(), 2000))
			}
			// The byte budget's measure of the pool, carried across derivations,
			// is the pool's own measure.
			if !held.sized || held.poolSize != recallPoolSize(held.pool) || held.size.owned < held.poolSize.owned {
				t.Fatalf("%s: mode %+v: retained corpus size %+v (pool %+v), pool measures %+v", stage, mode, held.size, held.poolSize, recallPoolSize(held.pool))
			}
		}
	}
}

func pageImage(page seam.PalaceRecallPage) string {
	page.ObservedAt = ""
	raw, _ := json.Marshal(page)
	return reviewBuiltAt.ReplaceAllString(string(raw), `"built_at":"-"`)
}
