package palace

// Review findings 1 to 3 on c465cb5 (embed round 3): an embedding request never
// lets the embedder cut its input, "m" and "m:latest" are one model in every
// cohort grouping, and repair re-embeds a stored vector no search can use.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// typedCause is the underlying cause type of a Palace typed error, or "".
func typedCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return ""
}

// Finding 1: truncate:false is on every request, so an over-long input is
// refused by the embedder and never stored as a prefix's vector under a receipt
// that hashes the whole input.
func TestEmbeddingRequestsNeverAllowTruncation(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if strings.Contains(string(raw), "LONGTEXT") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"the input length exceeds the context length"}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"fixture:latest","embeddings":[[1,0]]}`))
	}))
	defer server.Close()
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", TimeoutSeconds: 10})

	if _, _, err := store.generateEmbeddings(context.Background(), []string{"short"}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.MutateMemory(writerCtx(primeAgent), seam.PalaceMemoryMutation{CommandID: "long", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "LONGTEXT " + strings.Repeat("word ", 2000)}})
	if err != nil {
		t.Fatal(err)
	}
	id := saved.Memory.ID
	_, err = store.EmbedMemory(writerCtx(primeAgent), seam.PalaceEmbedRequest{CommandID: "embed-long", Database: "main", MemoryID: id})
	if typedCause(err) != embeddingInputTooLongCause {
		t.Fatalf("over-long embed = %v (cause %q); want %s", err, typedCause(err), embeddingInputTooLongCause)
	}
	store.mu.Lock()
	engine, readErr := store.readExistingEngineLocked("main")
	vector, receipts := len(engine.Memories[id].Vector), 0
	for _, receipt := range engine.EmbeddingReceipts {
		if receipt.MemoryID == id {
			receipts++
		}
	}
	store.mu.Unlock()
	if readErr != nil || vector != 0 || receipts != 0 {
		t.Fatalf("after a refused over-long embed: vector %d, receipts %d, %v; want neither", vector, receipts, readErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("requests = %d; want the short and the long one", len(bodies))
	}
	for _, body := range bodies {
		if !strings.Contains(body, `"truncate":false`) {
			t.Fatalf("request body lacks an explicit truncate:false: %.200s", body)
		}
	}
}

// Finding 2: the pin, the coverage grouping and the cohort projection all treat
// "m" and "m:latest" as the one model search already treats them as.
func TestLatestTagIsOneModelInEveryCohort(t *testing.T) {
	var best pinnedCohortCandidate
	consider(&best, seam.PalaceEmbeddingProfile{Model: "m", InputScheme: "scheme", Dimensions: 3}, "m:latest", "run-1", time.Now().UTC().Format(time.RFC3339Nano))
	if !best.found || best.cohort.Dimensions != 3 {
		t.Fatalf("a run profile for \"m\" under configured \"m:latest\" = %+v; want it to pin", best)
	}

	vector := func(id int64, model string) *Memory {
		return &Memory{ID: id, Vector: []float32{1, 2, 3}, EmbedModel: model, EmbedModelVersion: "scheme"}
	}
	snap := &snapshotData{Name: "fixture", Memories: map[int64]*Memory{1: vector(1, "m"), 2: vector(2, "m:latest")}}
	view := newStoreView("fixture", Generation{Database: "fixture", Sequence: 1, Digest: "d1"}, snap, slog.Default())
	defer view.Release()
	stats, err := view.VectorCohorts(context.Background())
	if err != nil || len(stats) != 1 || stats[0].Memories != 2 {
		t.Fatalf("VectorCohorts = %+v, %v; want one cohort of 2", stats, err)
	}
	counts, _, _, err := computeIndexCoverage(context.Background(), view, VectorCohort{Model: "other", InputScheme: "scheme", Dimensions: 3})
	if err != nil || len(counts.OtherCohorts) != 1 || counts.OtherCohorts[0].Memories != 2 {
		t.Fatalf("other cohorts = %+v, %v; want one cohort of 2", counts.OtherCohorts, err)
	}
	for _, model := range []string{"m", "m:latest"} {
		counts, _, _, err = computeIndexCoverage(context.Background(), view, VectorCohort{Model: model, InputScheme: "scheme", Dimensions: 3})
		if err != nil || counts.Embedded != 2 || len(counts.OtherCohorts) != 0 {
			t.Fatalf("pinned to %q: embedded %d, others %+v, %v; want 2 and none", model, counts.Embedded, counts.OtherCohorts, err)
		}
	}
}

// Finding 3: a stored vector of the configured model and scheme that no search
// can use (here, all zeros) is a repair target.
func TestRepairReembedsAnUnusableVectorOfTheConfiguredModel(t *testing.T) {
	profile := seam.PalaceEmbeddingProfile{Model: dimsModel, InputScheme: embeddingInputScheme}
	for name, bad := range map[string][]float32{"zero norm": {0, 0, 0}, "NaN": {float32(math.NaN()), 1, 1}} {
		memory := Memory{Vector: bad, EmbedModel: dimsModel, EmbedModelVersion: embeddingInputScheme}
		if !indexTargetEligible(memory, "repair", profile) {
			t.Fatalf("%s vector is not a repair target", name)
		}
	}

	f := newDimsFixture(t, 3)
	ids := f.seed(t, 3, 3)
	f.edit(t, func(engine *snapshotData) {
		memory := detached(*engine.Memories[ids[0]])
		memory.Vector = []float32{0, 0, 0}
		engine.Memories[ids[0]] = &memory
	})
	owner := NewIndexService(context.Background(), f.store)
	defer owner.Close()
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "repair-zero", Database: "main", Mode: "repair"})
	if err != nil {
		t.Fatal(err)
	}
	settled := waitIndexRunSettled(t, owner, started.RunID)
	if settled.State != seam.PalaceIndexState(indexStateCompleted) || settled.Succeeded != 1 || f.posts.Load() != 1 {
		t.Fatalf("repair = %+v, posts %d; want the zero vector re-embedded alone", settled, f.posts.Load())
	}
	memory, err := f.store.Get(context.Background(), "main", ids[0])
	if err != nil || !validEmbeddingVector(memory.Vector) {
		t.Fatalf("repaired vector = %v, %v; want a usable one", memory.Vector, err)
	}
}
