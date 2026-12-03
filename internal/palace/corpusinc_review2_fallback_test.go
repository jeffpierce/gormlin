//go:build !palacescale

package palace

// corpusinc_review2_fallback_test.go - corpusinc_review attempt 2: the
// fallbacks the second reviewer's world does not reach. A View that is not
// the Store's (here a wrapper hiding it) has no engine to compare: the next
// corpus must be rebuilt with cause delta_unknown, retained without a mark,
// and the Store View after it must rebuild again (delta_unknown: nothing to
// compare against) rather than derive from a corpus whose engine is unknown.
// A pool narrowed past the archive filter is rebuilt per call, never
// retained. Each answer equals a full build; each rebuild is one INFO with
// its cause.

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type cr2HiddenView struct{ View }

func TestCorpusincReview2FallbacksRebuildWithTheirCause(t *testing.T) {
	w := newCR2World(t, 4242, 0)
	for range 20 {
		w.save("dex")
	}
	logs := &syncBuffer{}
	authority := NewAuthorityProjection(w.store, slog.New(slog.DiscardHandler))
	svc := NewRecallService(w.store, nil, authority, authority, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	active := recallNormalized{Filter: RecallPoolFilter{Archive: "active"}, Intent: AuthorityIntentCurrent}
	narrowed := recallNormalized{Filter: RecallPoolFilter{Archive: "active", MemoryType: "note"}, Intent: AuthorityIntentCurrent}
	step := func(name string, normalized recallNormalized, hide bool, wantCause string) {
		t.Helper()
		before := logs.String()
		view, err := w.store.AcquireView(w.ctx, "dex")
		if err != nil {
			t.Fatal(err)
		}
		defer view.Release()
		var asked View = view
		if hide {
			asked = cr2HiddenView{view}
		}
		got, _, err := svc.recallCorpusFor(w.ctx, asked, normalized, seam.PalaceEmbeddingProfile{}, svc.log)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		built, err := svc.buildRecallCorpus(w.ctx, view, normalized, seam.PalaceEmbeddingProfile{}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("%s: build: %v", name, err)
		}
		if diff := cr2CorpusDiff(got, built); diff != "" {
			t.Fatalf("%s: differs from a full build: %s", name, diff)
		}
		lines := strings.TrimPrefix(logs.String(), before)
		decision := "none"
		for _, line := range strings.Split(lines, "\n") {
			if strings.Contains(line, `msg="recall corpus `) {
				decision = line
			}
		}
		t.Logf("%s: %s", name, decision)
		if wantCause != "" && (!strings.Contains(decision, "level=INFO") || !strings.Contains(decision, "cause="+wantCause)) {
			t.Fatalf("%s: want one INFO rebuild with cause=%s, got %s", name, wantCause, decision)
		}
		if wantCause == "" && !strings.Contains(decision, `msg="recall corpus derived"`) {
			t.Fatalf("%s: want a derivation, got %s", name, decision)
		}
	}
	step("first use", active, false, "no_retained_corpus")
	w.save("dex")
	step("a save, then a View that is not the Store's", active, true, "delta_unknown")
	w.save("dex")
	step("a save, then the Store's View after an unmarked corpus", active, false, "delta_unknown")
	w.save("dex")
	step("a save, then the Store's View after a marked corpus", active, false, "")
	step("a narrowed pool", narrowed, false, "narrowed_pool")
	step("the narrowed pool again (never retained)", narrowed, false, "narrowed_pool")
	if n := strings.Count(logs.String(), "level=WARN") + strings.Count(logs.String(), "level=ERROR"); n != 0 {
		t.Fatalf("%d WARN/ERROR lines:\n%s", n, logs.String())
	}
}
