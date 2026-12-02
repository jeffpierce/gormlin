package palace

// Gate findings 3, 4 and 5 on 751fbd85f (embed round 2): an index run learns
// the configured model's dimensions from its first real embedding and nothing
// else; repair then targets same-model vectors of another size, a later
// embedding of another size fails its item, and a run interrupted before it
// learned anything resumes at boot.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const dimsModel = "test-embed:latest"

// dimsFixture is a store whose embedder returns vectors of size dims.Load(),
// counting every request by path so a test can prove nothing but /api/embed is
// called.
type dimsFixture struct {
	store        *Store
	cfg          EmbeddingConfig
	dims         atomic.Int32 // size of every reply
	later        atomic.Int32 // when non-zero, the size from the second reply on
	refuse       atomic.Int32 // this many first requests are refused as over-context
	hold         atomic.Value // func(request number), called before each reply
	posts, other atomic.Int32
	logs         dimsLogBuffer
}

// dimsLogBuffer is the fixture's log sink. Index workers write to it while the
// test reads it, so it is locked (a -race report at :264 against
// index_worker.go's logging otherwise).
type dimsLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *dimsLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *dimsLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newDimsFixture(t *testing.T, dims int) *dimsFixture {
	t.Helper()
	f := &dimsFixture{}
	f.dims.Store(int32(dims))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			f.other.Add(1)
			http.NotFound(w, r)
			return
		}
		n := f.posts.Add(1)
		if hold, ok := f.hold.Load().(func(int32)); ok {
			hold(n)
		}
		if n <= f.refuse.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"the input length exceeds the context length"}`))
			return
		}
		size := f.dims.Load()
		if n > 1 && f.later.Load() != 0 {
			size = f.later.Load()
		}
		values := make([]string, size)
		for i := range values {
			values[i] = fmt.Sprintf("%d", i+1)
		}
		fmt.Fprintf(w, `{"model":%q,"embeddings":[[%s]]}`, dimsModel, strings.Join(values, ","))
	}))
	t.Cleanup(server.Close)
	store, err := Open(context.Background(), t.TempDir(), "main", slog.New(slog.NewJSONHandler(&f.logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.store, f.cfg = store, EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: dimsModel, TimeoutSeconds: 10}
	store.ConfigureEmbedding(f.cfg)
	return f
}

// seed saves one memory per entry and then stores the given vector on it as if
// the configured model had made it (nil leaves it unembedded). Automatic
// embedding jobs are cleared, so only the index run under test embeds anything.
func (f *dimsFixture) seed(t *testing.T, sizes ...int) []int64 {
	t.Helper()
	ids := make([]int64, len(sizes))
	for i := range sizes {
		saved, err := f.store.MutateMemory(writerCtx(primeAgent), saveMutation(fmt.Sprintf("seed-%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = saved.Memory.ID
	}
	f.edit(t, func(engine *snapshotData) {
		for i, id := range ids {
			memory := detached(*engine.Memories[id])
			memory.Vector, memory.EmbedModel, memory.EmbedModelVersion = nil, "", ""
			if sizes[i] > 0 {
				memory.Vector = make([]float32, sizes[i])
				for j := range memory.Vector {
					memory.Vector[j] = 1
				}
				memory.EmbedModel, memory.EmbedModelVersion = dimsModel, embeddingInputScheme
			}
			engine.Memories[id] = &memory
		}
		engine.AutoEmbeds = map[int64]autoEmbedJob{}
	})
	return ids
}

func (f *dimsFixture) edit(t *testing.T, change func(*snapshotData)) {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	engine, err := f.store.readExistingEngineLocked("main")
	if err != nil {
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	change(candidate)
	f.store.engines["main"] = candidate
	if err := f.store.saveSnapshotLocked("main"); err != nil {
		t.Fatal(err)
	}
}

func (f *dimsFixture) vectorLen(t *testing.T, id int64) int {
	t.Helper()
	memory, err := f.store.Get(context.Background(), "main", id)
	if err != nil {
		t.Fatal(err)
	}
	return len(memory.Vector)
}

func (f *dimsFixture) run(t *testing.T, runID string) indexRun {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	engine, err := f.store.readExistingEngineLocked("main")
	if err != nil {
		t.Fatal(err)
	}
	return cloneIndexRun(engine.IndexRuns[runID])
}

// Finding 3: a same-model vector whose size differs from what the model
// returns now is a repair target. The search gate (embeddingCompatible,
// semantic_search.go) already excludes it, so before this nothing ever fixed it.
func TestRepairTargetsSameModelVectorsOfAnotherSize(t *testing.T) {
	t.Run("learned from a definite target", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		ids := f.seed(t, 0, 2, 3) // missing, wrong size, right size
		owner := NewIndexService(context.Background(), f.store)
		defer owner.Close()
		started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "repair-1", Database: "main", Mode: "repair"})
		if err != nil || started.Total != 1 {
			t.Fatalf("start = %+v, %v; want only the missing vector targeted before dimensions are known", started, err)
		}
		settled := waitIndexRunSettled(t, owner, started.RunID)
		if settled.State != seam.PalaceIndexState(indexStateCompleted) || settled.Total != 2 || settled.Succeeded != 2 {
			t.Fatalf("settled = %+v; want the wrong-size vector added and repaired", settled)
		}
		if f.vectorLen(t, ids[0]) != 3 || f.vectorLen(t, ids[1]) != 3 || f.posts.Load() != 2 {
			t.Fatalf("vectors = %d,%d posts=%d; want both repaired to 3 with two embeds", f.vectorLen(t, ids[0]), f.vectorLen(t, ids[1]), f.posts.Load())
		}
		if _, targeted := f.run(t, started.RunID).Targets[ids[2]]; targeted || f.other.Load() != 0 {
			t.Fatalf("right-size vector targeted=%v, non-embed requests=%d", targeted, f.other.Load())
		}
	})
	t.Run("mixed sizes with no other target probe once", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		ids := f.seed(t, 3, 2, 3)
		owner := NewIndexService(context.Background(), f.store)
		defer owner.Close()
		started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "repair-2", Database: "main", Mode: "repair"})
		if err != nil || started.Total != 1 {
			t.Fatalf("start = %+v, %v; want one probe target", started, err)
		}
		settled := waitIndexRunSettled(t, owner, started.RunID)
		if settled.Total != 2 || settled.Succeeded != 2 || f.vectorLen(t, ids[1]) != 3 {
			t.Fatalf("settled = %+v, wrong-size vector now %d; want it repaired", settled, f.vectorLen(t, ids[1]))
		}
		if _, targeted := f.run(t, started.RunID).Targets[ids[2]]; targeted {
			t.Fatal("a right-size vector other than the probe was re-embedded")
		}
	})
	t.Run("one size and nothing missing costs nothing", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		f.seed(t, 3, 3)
		owner := NewIndexService(context.Background(), f.store)
		defer owner.Close()
		started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "repair-3", Database: "main", Mode: "repair"})
		if err != nil || started.Total != 0 || f.posts.Load() != 0 {
			t.Fatalf("start = %+v, %v, posts=%d; want an empty run and no embedding", started, err, f.posts.Load())
		}
	})
	profile := seam.PalaceEmbeddingProfile{Model: dimsModel, InputScheme: embeddingInputScheme, Dimensions: 3}
	same := Memory{Vector: []float32{1, 1}, EmbedModel: dimsModel, EmbedModelVersion: embeddingInputScheme}
	if !indexTargetEligible(same, "repair", profile) {
		t.Fatal("indexTargetEligible: a same-model 2-dimension vector is not a repair target under a 3-dimension profile")
	}
	same.Vector = []float32{1, 1, 1}
	if indexTargetEligible(same, "repair", profile) {
		t.Fatal("indexTargetEligible: a right-size same-model vector is a repair target")
	}
}

// Finding 4: once a run has learned its size, an embedding of another size
// fails that item with a typed cause and is not stored.
func TestIndexRunFailsAnEmbeddingOfAnotherSize(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0, 0)
	f.later.Store(4) // the second request returns 4 dimensions
	owner := NewIndexService(context.Background(), f.store)
	defer owner.Close()
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "all-1", Database: "main", Mode: "all"})
	if err != nil {
		t.Fatal(err)
	}
	settled := waitIndexRunSettled(t, owner, started.RunID)
	if settled.State != seam.PalaceIndexState(indexStateCompletedErrors) || settled.Succeeded != 1 || settled.Failed != 1 {
		t.Fatalf("settled = %+v; want one success and one failure", settled)
	}
	target := f.run(t, started.RunID).Targets[ids[1]]
	if target.State != "failed" || target.Code != string(seam.CodeProviderRejected) || !strings.Contains(target.Message, "4 dimensions") {
		t.Fatalf("second target = %+v; want a typed provider_rejected failure naming the size", target)
	}
	if f.vectorLen(t, ids[0]) != 3 || f.vectorLen(t, ids[1]) != 0 {
		t.Fatalf("vectors = %d,%d; want the mismatched one not stored", f.vectorLen(t, ids[0]), f.vectorLen(t, ids[1]))
	}

	// The typed cause, straight from the embedding path under a captured profile.
	captured := withCapturedEmbedding(context.Background(), f.cfg, &seam.PalaceEmbeddingProfile{Model: dimsModel, InputScheme: embeddingInputScheme, Dimensions: 3})
	_, _, err = f.store.generateEmbedding(captured, "text")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "embedding_dimensions_changed" {
		t.Fatalf("captured 3-dimension profile against a 4-dimension reply = %#v", err)
	}
}

// Finding 5: a run interrupted before its first successful embedding has
// dimensions 0, meaning not yet known. Boot resumes it and it learns them.
func TestBootResumesARunThatNeverLearnedItsDimensions(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0)
	f.edit(t, func(engine *snapshotData) {
		engine.IndexRuns["early"] = indexRun{RunID: "early", CommandID: "start-early", Database: "main", Archive: "active", Mode: "missing",
			State: indexStateRunning, Sequence: 1, Attempt: 1, Revision: 1, Config: f.cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(),
			Profile: seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: dimsModel, InputScheme: embeddingInputScheme},
			Targets: map[int64]indexTarget{ids[0]: {MemoryID: ids[0], UpdatedAt: engine.Memories[ids[0]].UpdatedAt.UTC().Format(timeRFC3339Nano)}},
			Issues:  map[int64]indexIssue{}, Total: 1, Pending: 1}
	})
	owner := NewIndexServiceDeferred(context.Background(), f.store)
	defer owner.Close()
	owner.RecoverAtBoot()
	settled := waitIndexRunSettled(t, owner, "early")
	if settled.State != seam.PalaceIndexState(indexStateCompleted) || settled.Succeeded != 1 {
		t.Fatalf("resumed run settled as %+v; want completed", settled)
	}
	if run := f.run(t, "early"); run.Profile.Dimensions != 3 || f.vectorLen(t, ids[0]) != 3 {
		t.Fatalf("profile dimensions %d, vector %d; want both learned as 3", run.Profile.Dimensions, f.vectorLen(t, ids[0]))
	}
	if strings.Contains(f.logs.String(), "captured_profile_unavailable") {
		t.Fatalf("boot refused the run: %s", f.logs.String())
	}
}
