//go:build !palacescale

package palace

// recall_corpus_flight_test.go — one build per retained corpus key however
// many recalls ask at once (recall_corpus_flight.go). The build is held at a
// gate inside it (the authority exclusion every current-intent build calls),
// so the order is exact: the first caller starts it and gives up, its View is
// released, seven more join, one of them gives up too, then the gate opens.
// Exactly one build ran, the six patient callers got its corpus, the slot
// retained it, and the build read its own borrow of the engine. A build that
// fails hands its error to everyone waiting and leaves nothing behind: the
// next call builds again and succeeds.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type gatedExclusion struct {
	inner   RecallAuthorityExclusion
	calls   atomic.Int64
	entered chan struct{}
	release chan struct{}
	fail    atomic.Bool
}

func (g *gatedExclusion) ExcludedMemoryIDs(ctx context.Context, database string, claims []ClassedSemanticEdge) (map[int64]struct{}, error) {
	g.calls.Add(1)
	g.entered <- struct{}{}
	<-g.release
	if g.fail.Load() {
		return nil, errors.New("gated exclusion failed on purpose")
	}
	return g.inner.ExcludedMemoryIDs(ctx, database, claims)
}

func TestRecallCorpusBuildsOncePerKey(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	storeLogs := &syncBuffer{} // a View read after its release WARNs here
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewTextHandler(storeLogs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for i := range 40 {
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("flight-%d", i), Database: "main",
			Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("squirtle %d", i), Content: "wartortle blastoise"}}); err != nil {
			t.Fatal(err)
		}
	}
	logs := &syncBuffer{}
	gate := &gatedExclusion{inner: NewAuthorityProjection(store, quiet), entered: make(chan struct{}, 8), release: make(chan struct{})}
	svc := NewRecallService(store, nil, nil, gate, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	active := recallNormalized{Filter: RecallPoolFilter{Archive: "active"}, Intent: AuthorityIntentCurrent}
	type result struct {
		corpus *recallCorpus
		err    error
	}
	ask := func(ctx context.Context, normalized recallNormalized, out chan<- result) View {
		view, err := store.AcquireView(ctx, "main")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			corpus, _, err := svc.recallCorpusFor(ctx, view, normalized, seam.PalaceEmbeddingProfile{}, svc.log)
			out <- result{corpus, err}
		}()
		return view
	}
	joined := func(key recallCorpusKey) int {
		svc.corpora.mu.Lock()
		defer svc.corpora.mu.Unlock()
		if f := svc.corpora.flights[key]; f != nil {
			return f.joined
		}
		return -1
	}

	// The first caller starts the build, then gives up and releases its View.
	leaderCtx, leaderGiveUp := context.WithCancel(ctx)
	leaderOut := make(chan result, 1)
	leaderView := ask(leaderCtx, active, leaderOut)
	<-gate.entered
	leaderGiveUp()
	if r := <-leaderOut; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("the caller that gave up got %v, want context.Canceled", r.err)
	}
	leaderView.Release()
	key := recallCorpusKeyFor(leaderView, active, seam.PalaceEmbeddingProfile{})

	// Seven more join the build in flight; one of them gives up as well.
	patient := make(chan result, 6)
	var views []View
	for range 6 {
		views = append(views, ask(ctx, active, patient))
	}
	impatientCtx, impatientGiveUp := context.WithCancel(ctx)
	impatientOut := make(chan result, 1)
	views = append(views, ask(impatientCtx, active, impatientOut))
	for deadline := time.Now().Add(10 * time.Second); joined(key) < 7; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("seven callers should have joined the build in flight, %d did", joined(key))
		}
	}
	impatientGiveUp()
	if r := <-impatientOut; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("the joined caller that gave up got %v, want context.Canceled", r.err)
	}
	close(gate.release)
	var first *recallCorpus
	for range 6 {
		r := <-patient
		if r.err != nil || r.corpus == nil || (first != nil && r.corpus != first) {
			t.Fatalf("a patient caller got corpus %p err %v; the first got %p", r.corpus, r.err, first)
		}
		first = r.corpus
	}
	for _, v := range views {
		v.Release()
	}
	text := logs.String()
	if n := gate.calls.Load(); n != 1 || strings.Count(text, `msg="recall corpus rebuilt"`) != 1 {
		t.Fatalf("eight callers of one key ran %d builds (%d rebuilt lines), want 1:\n%s", n, strings.Count(text, `msg="recall corpus rebuilt"`), tail(text, 3000))
	}
	if got := strings.Count(text, `msg="recall corpus joined a build in flight"`); got != 7 || strings.Count(text, `msg="recall corpus wait abandoned"`) != 2 {
		t.Fatalf("want 7 joined and 2 abandoned DEBUG lines, got %d and %d", got, strings.Count(text, `msg="recall corpus wait abandoned"`))
	}
	if held := svc.corpora.get(key); held != first || strings.Contains(storeLogs.String(), CauseProjectionViewReleased) || joined(key) != -1 {
		t.Fatalf("after the build: retained %p (want %p), flight still listed %v, store log %s", held, first,
			joined(key) != -1, storeLogs.String())
	}

	// A build that fails: every waiter gets its error, nothing is left in
	// flight, and the next call builds again.
	all := recallNormalized{Filter: RecallPoolFilter{Archive: "all"}, Intent: AuthorityIntentCurrent}
	gate.fail.Store(true)
	gate.release = make(chan struct{})
	failed := make(chan result, 3)
	views = views[:0]
	views = append(views, ask(ctx, all, failed))
	<-gate.entered
	views = append(views, ask(ctx, all, failed), ask(ctx, all, failed))
	allKey := recallCorpusKeyFor(views[0], all, seam.PalaceEmbeddingProfile{})
	for deadline := time.Now().Add(10 * time.Second); joined(allKey) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("two callers should have joined the failing build, %d did", joined(allKey))
		}
	}
	close(gate.release)
	for range 3 {
		if r := <-failed; r.err == nil || !strings.Contains(r.err.Error(), "failed on purpose") {
			t.Fatalf("a caller of the failing build got %v", r.err)
		}
	}
	gate.fail.Store(false)
	gate.release = make(chan struct{})
	close(gate.release)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); <-gate.entered }()
	again := make(chan result, 1)
	views = append(views, ask(ctx, all, again))
	if r := <-again; r.err != nil || r.corpus == nil || joined(allKey) != -1 || svc.corpora.get(allKey) != r.corpus {
		t.Fatalf("after a failed build the next call got %v (corpus %p), flight left %v", r.err, r.corpus, joined(allKey) != -1)
	}
	wg.Wait()
	for _, v := range views {
		v.Release()
	}
	if got := strings.Count(logs.String(), `msg="recall corpus build failed"`); got != 1 {
		t.Fatalf("want one WARN for the failed build, got %d", got)
	}
}
