//go:build !palacescale

package palace

// corpusinc_review_fallback_test.go — corpusinc_review (gormlin_bugs:580):
// the fallbacks. Each stage makes one kind of change, then recalls in all six
// archive x intent modes; every answer must equal a brand new service's full
// rebuild over the same ViewSet, and the corpus decision the long-lived
// service logged must be the expected one: rebuilt (INFO, with its cause) for
// first use, a bulk import, an external touch of the files, an external
// restore of older files, an embedding configuration or model change, the
// overlay limit and a byte-budget eviction; derived for one save; reused for
// a checkpoint.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var crModes = []seam.RecallOptions{{Archive: "active", AuthorityIntent: "current"}, {Archive: "all", AuthorityIntent: "current"},
	{Archive: "archived", AuthorityIntent: "current"}, {Archive: "active", AuthorityIntent: "historical"},
	{Archive: "all", AuthorityIntent: "historical"}, {Archive: "archived", AuthorityIntent: "historical"}}

// stage recalls every mode over one ViewSet, compares each page with a fresh
// rebuild, and returns what the long-lived service logged meanwhile.
func (w *crWorld) stage(name string, modes []seam.RecallOptions) map[string]int {
	t := w.t
	t.Helper()
	before, _ := w.log.snapshot()
	views, err := w.store.AcquireViews(w.ctx, []string{"main"})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer views.Release()
	for _, mode := range modes {
		for _, query := range []string{"charizard fire", "pokedex:151 kanto/route_1", "zzqx"} {
			opts := mode
			opts.Query, opts.Limit = query, 15
			vector, profile, err := NewStoreRecallEmbedder(w.store).EmbedRecallQuery(w.ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			got, err1 := w.svc.recallOnViews(w.ctx, views, []string{"main"}, opts, vector, profile)
			want, err2 := crFresh(w.store).recallOnViews(w.ctx, views, []string{"main"}, opts, vector, profile)
			if err1 != nil || err2 != nil {
				t.Fatalf("%s: %+v: %v / %v", name, opts, err1, err2)
			}
			if g, wt := crPage(got), crPage(want); g != wt {
				t.Fatalf("%s: %+v answered differently from a fresh rebuild:\n got %s\nwant %s", name, opts, g, wt)
			}
		}
	}
	after, tail := w.log.snapshot()
	delta := map[string]int{}
	for k, v := range after {
		if v != before[k] && strings.HasPrefix(k, "recall corpus") || strings.HasPrefix(k, "warn+") && v != before[k] {
			delta[k] = v - before[k]
		}
	}
	t.Logf("%s: %v", name, delta)
	if testing.Verbose() && strings.Contains(name, "restore") {
		t.Logf("%s log tail:\n%s", name, tail)
	}
	return delta
}

func (w *crWorld) expect(name string, delta map[string]int, key string, n int) {
	w.t.Helper()
	if delta[key] != n {
		w.t.Errorf("%s: %q = %d, want %d (all: %v)", name, key, delta[key], n, delta)
	}
}

func crCopy(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCorpusincReviewFallbacksRebuildAndSayWhy(t *testing.T) {
	w := newCRWorld(t, 7777, 0, false)
	for range 100 {
		w.saveNew("main")
	}
	all := crModes
	one := crModes[:1]
	d := w.stage("first use", all)
	w.expect("first use", d, "recall corpus rebuilt cause=no_retained_corpus", 6)

	w.saveNew("main")
	d = w.stage("one save", all)
	w.expect("one save", d, "recall corpus derived", 6)
	w.expect("one save", d, "recall corpus rebuilt", 0)

	backup := t.TempDir()
	gob, wal := filepath.Join(w.dir, "main.gob"), journalPath(w.dir, "main")
	crCopy(t, gob, filepath.Join(backup, "main.gob"))
	crCopy(t, wal, filepath.Join(backup, "main.wal"))

	if err := w.store.checkpointOffLock("main", "corpusinc_review"); err != nil {
		t.Fatal(err)
	}
	d = w.stage("checkpoint", all)
	w.expect("checkpoint", d, "recall corpus rebuilt", 0)
	w.expect("checkpoint", d, "recall corpus derived", 0)

	for range 70 {
		w.saveNew("main")
	}
	d = w.stage("bulk import of 70", all)
	w.expect("bulk import of 70", d, "recall corpus rebuilt cause=delta_too_large", 6)

	// A touch reloads the same bytes: the same Generation, so the retained
	// corpus answers as is; the first write after it finds every memory a new
	// pointer (the reload) and must rebuild, not derive.
	w.touch("main")
	d = w.stage("external touch", all)
	w.expect("external touch", d, "recall corpus rebuilt", 0)
	w.expect("external touch", d, "recall corpus derived", 0)
	w.saveNew("main")
	d = w.stage("one save after the external touch", all)
	w.expect("one save after the external touch", d, "recall corpus rebuilt cause=delta_too_large", 6)

	crCopy(t, filepath.Join(backup, "main.gob"), gob)
	crCopy(t, filepath.Join(backup, "main.wal"), wal)
	d = w.stage("external restore of older files", all)
	w.expect("external restore of older files", d, "recall corpus rebuilt cause=delta_too_large", 6)
	if view, err := w.store.AcquireView(w.ctx, "main"); err == nil {
		if n := view.MemoryCount(); n != 101 { // the backup was taken after the 101st save
			t.Errorf("after the external restore the engine holds %d memories, want the backup's 101", n)
		}
		view.Release()
	}

	w.rev++
	w.configure()
	d = w.stage("configuration revision", all)
	w.expect("configuration revision", d, "recall corpus rebuilt cause=no_retained_corpus", 6)

	w.rev, w.model = w.rev+1, "cr-embed:v2"
	w.configure()
	d = w.stage("embedding model", all)
	w.expect("embedding model", d, "recall corpus rebuilt cause=no_retained_corpus", 6)

	overlay := 0
	for i := range 80 {
		w.ids["main"] = w.ids["main"][:0]
		for id := int64(1); id <= 101; id++ {
			w.ids["main"] = append(w.ids["main"], id)
		}
		w.rewrite("main", int64(1+i), "fresh")
		overlay += w.stage(fmt.Sprintf("rewrite %d", i), one)["recall corpus rebuilt cause=overlay_limit"]
	}
	if overlay == 0 {
		t.Errorf("80 one-at-a-time text rewrites with the 64 floor never hit overlay_limit")
	}

	w.svc.corpora.mu.Lock()
	w.svc.corpora.budget = 1
	w.svc.corpora.mu.Unlock()
	w.stage("budget 1 byte: active/current", one)
	w.stage("budget 1 byte: all/current", crModes[1:2])
	d = w.stage("budget 1 byte: back to active/current", one)
	w.expect("budget eviction", d, "recall corpus rebuilt cause=no_retained_corpus", 1)
}
