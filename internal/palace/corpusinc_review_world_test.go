//go:build !palacescale

package palace

// corpusinc_review_world_test.go — corpusinc_review (gormlin_bugs:580): the
// reviewer's own random world for the derived recall corpus, written apart
// from the builder's recall_corpus_derive_test.go. Two databases; a fake
// embedder whose vector hashes the model, a salt and the text, so a stale
// vector moves a dense score (the builder's server answers one constant
// vector for every text); and long random runs of real Store writes: save,
// rewrite with new text, with the same text, with only metadata, archive
// toggles, edits, label-only rewrites, delete, copy_forward, supersede
// (copy_forward, new text and a supersedes link), embed (sometimes under a new
// salt, so the same text gets a new vector), links and unlinks, off-lock
// checkpoints, external file touches (the engine reloads from disk) and
// embedding configuration changes. Checks are skipped at random so a retained
// corpus is often several generations old when it is next derived.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var crVocab = []string{"charizard", "Charizard", "CHARMANDER", "fire", "fire-type", "flying", "blaze", "kanto", "johto",
	"route", "berry", "oran", "sitrus", "pokedex", "evolution", "mega.evolution", "level", "36", "151", "025",
	"kanto/route_1", `C:\pokedex\gen1.txt`, "internal/palace/recall_corpus_derive.go", "pokedex:151", "main:7",
	"POKE-25", "GORM-580", "deadbeef1", "a78056d30", "v2.0.1-rc.1", "v1.2.3", `"move failed: no PP"`,
	"Pikachu_Thunderbolt", "FieldStats", "ünïcödé", "日本語", "the", "a", "of", "x.y.z", "under_score", "re-indexed"}

var crDBs = []string{"main", "pokedex"}

type crEmbedder struct {
	server *httptest.Server
	salt   atomic.Int64
}

func newCREmbedder(t *testing.T) *crEmbedder {
	e := &crEmbedder{}
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"cr-embed:latest","digest":"sha256:%s"},{"name":"cr-embed:v2","digest":"sha256:%s"}]}`,
				strings.Repeat("b", 64), strings.Repeat("c", 64))
		case "/api/embed":
			var req struct {
				Model string          `json:"model"`
				Input json.RawMessage `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var inputs []string
			var one string
			if json.Unmarshal(req.Input, &one) == nil {
				inputs = []string{one}
			} else if err := json.Unmarshal(req.Input, &inputs); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			reply := struct {
				Model      string      `json:"model"`
				Embeddings [][]float32 `json:"embeddings"`
			}{Model: req.Model}
			salt := e.salt.Load()
			for _, input := range inputs {
				reply.Embeddings = append(reply.Embeddings, crVector(req.Model, salt, input))
			}
			_ = json.NewEncoder(w).Encode(reply)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.server.Close)
	return e
}

func crVector(model string, salt int64, input string) []float32 {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", model, salt, input)))
	v := make([]float32, 8)
	for i := range v {
		v[i] = float32(int(sum[i])-128)/128 + 0.01
	}
	return v
}

// crLog counts the recall corpus decisions by message, cause and level, and
// keeps the last lines for a failure report.
type crLog struct {
	mu     sync.Mutex
	counts map[string]int
	levels map[string]slog.Level
	tail   []string
}

type crLogHandler struct{ l *crLog }

func (h crLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h crLogHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h crLogHandler) WithGroup(string) slog.Handler            { return h }
func (h crLogHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %q", r.Level, r.Message)
	cause := ""
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		if a.Key == "cause" {
			cause = a.Value.String()
		}
		return true
	})
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	if strings.HasPrefix(r.Message, "recall corpus ") {
		h.l.counts[r.Message]++
		if cause != "" {
			h.l.counts[r.Message+" cause="+cause]++
		}
		h.l.counts[r.Message+" level="+r.Level.String()]++
	}
	if r.Level >= slog.LevelWarn {
		h.l.counts["warn+ "+r.Message+" cause="+cause]++
	}
	if h.l.tail = append(h.l.tail, b.String()); len(h.l.tail) > 40 {
		h.l.tail = h.l.tail[len(h.l.tail)-40:]
	}
	return nil
}

func (l *crLog) snapshot() (map[string]int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]int{}
	for k, v := range l.counts {
		out[k] = v
	}
	return out, strings.Join(l.tail, "\n")
}

type crLink struct {
	from, to int64
	relation RelationType
}

type crWorld struct {
	t       *testing.T
	ctx     context.Context
	dir     string
	store   *Store
	emb     *crEmbedder
	r       *rand.Rand
	ids     map[string][]int64
	seen    map[string]map[int64]struct{}
	links   map[string][]crLink
	n       int
	log     *crLog
	svc     *RecallService
	rev     uint64
	model   string
	terms   map[string]struct{}
	anchors map[anchorIdentity]struct{}
	held    []ViewSet
	checks  int
	counts  map[string]int
}

func newCRWorld(t *testing.T, seed uint64, floor int, autoEmbed bool) *crWorld {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", quiet)
	if err != nil {
		t.Fatal(err)
	}
	w := &crWorld{t: t, ctx: ctx, dir: dir, store: store, emb: newCREmbedder(t), r: rand.New(rand.NewPCG(seed, 0x5eedc0de)),
		ids: map[string][]int64{}, seen: map[string]map[int64]struct{}{}, links: map[string][]crLink{},
		log: &crLog{counts: map[string]int{}, levels: map[string]slog.Level{}}, rev: 1, model: "cr-embed:latest",
		terms: map[string]struct{}{}, anchors: map[anchorIdentity]struct{}{}, counts: map[string]int{}}
	t.Cleanup(func() {
		for _, views := range w.held {
			views.Release()
		}
		_ = store.Close()
	})
	w.configure()
	if autoEmbed { // registered after the store's cleanup, so it closes first
		index := NewIndexService(ctx, store)
		t.Cleanup(func() { _ = index.Close() })
	}
	for _, word := range crVocab {
		w.learn(word)
	}
	authority := NewAuthorityProjection(store, quiet)
	w.svc = NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, slog.New(crLogHandler{l: w.log}))
	w.svc.deltaFloor = floor
	return w
}

func (w *crWorld) configure() {
	w.store.ConfigureEmbedding(EmbeddingConfig{Revision: w.rev, OllamaURL: w.emb.server.URL, Model: w.model, TimeoutSeconds: 10})
}

func (w *crWorld) learn(text string) {
	for _, token := range TokenizeFieldStats(text) {
		w.terms[token] = struct{}{}
	}
	for _, anchor := range Parse(text) {
		w.anchors[anchorIdentity{Kind: anchor.Kind, Normalized: anchor.Normalized}] = struct{}{}
	}
}

func (w *crWorld) text(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = crVocab[w.r.IntN(len(crVocab))]
	}
	text := strings.Join(parts, " ")
	w.learn(text)
	return text
}

func (w *crWorld) labels(most int) []string {
	var out []string
	for range w.r.IntN(most + 1) {
		out = append(out, crVocab[w.r.IntN(len(crVocab))])
	}
	return out
}

func (w *crWorld) query() string {
	switch w.r.IntN(6) {
	case 0:
		return "zzqx nothing matches this"
	case 1:
		return crVocab[w.r.IntN(len(crVocab))]
	default:
		return w.text(1 + w.r.IntN(4))
	}
}

func (w *crWorld) mutate(db string, m seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	w.n++
	m.CommandID, m.Database = fmt.Sprintf("cr-%d", w.n), db
	receipt, err := w.store.MutateMemory(w.ctx, m)
	if err == nil && receipt.Memory.ID != 0 {
		if w.seen[db] == nil {
			w.seen[db] = map[int64]struct{}{}
		}
		w.seen[db][receipt.Memory.ID] = struct{}{}
	}
	return receipt, err
}

func (w *crWorld) freshMemory(id int64) seam.PalaceMemory {
	return seam.PalaceMemory{ID: id, MemoryType: []string{"note", "fact", "pokemon"}[w.r.IntN(3)], Subject: w.text(1 + w.r.IntN(3)),
		Content: w.text(2 + w.r.IntN(12)), Keywords: w.labels(3), Tags: w.labels(2), Foundational: w.r.IntN(7) == 0,
		Archived: w.r.IntN(6) == 0}
}

func (w *crWorld) stored(db string, id int64) (Memory, bool) {
	view, err := w.store.AcquireView(w.ctx, db)
	if err != nil {
		w.t.Errorf("view %s: %v", db, err)
		return Memory{}, false
	}
	defer view.Release()
	return view.Memory(id)
}

func (w *crWorld) pick(db string) int64 { return w.ids[db][w.r.IntN(len(w.ids[db]))] }

func (w *crWorld) saveNew(db string) string {
	receipt, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "save", Memory: w.freshMemory(0)})
	if err != nil {
		return "save refused: " + err.Error()
	}
	w.ids[db] = append(w.ids[db], receipt.Memory.ID)
	return fmt.Sprintf("save %s:%d", db, receipt.Memory.ID)
}

// touch moves the database snapshot's modification time, so the Store's file
// record no longer matches and the next access reloads the engine from disk:
// every memory comes back as a new pointer with the same content.
func (w *crWorld) touch(db string) string {
	path := filepath.Join(w.dir, db+".gob")
	at := time.Now().Add(time.Duration(w.n+1) * time.Minute)
	if err := os.Chtimes(path, at, at); err != nil {
		return "touch refused: " + err.Error()
	}
	w.counts["touch"]++
	return "touch " + db
}

func crSortedTerms(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for term := range m {
		out = append(out, term)
	}
	slices.Sort(out)
	return out
}
