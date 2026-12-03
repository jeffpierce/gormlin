//go:build !palacescale

package palace

// engine_review_cow_kinds_test.go - cowmaps review (gormlin_bugs:581): every
// copy-on-write commit kind, one at a time, across three databases while a
// view of each is held and cowWatch (engine_review_cow_watch_test.go) images
// every engine. A single write through any published engine, its maps, its
// memories, edges or run targets fails here; under -race the watch's pure
// readers report it as a race too.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type cowOps struct {
	t     *testing.T
	ctx   context.Context
	store *Store
	dir   string
	logs  *syncBuffer
	n     atomic.Int64
}

func newCOWOps(t *testing.T, delay time.Duration) *cowOps {
	t.Helper()
	o := &cowOps{t: t, ctx: context.Background(), dir: t.TempDir(), logs: &syncBuffer{}}
	store, err := Open(o.ctx, o.dir, "main", slog.New(slog.NewTextHandler(o.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: cowReviewServer(t, delay).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	store.mu.Lock()
	err = store.createLocked("second", "review")
	store.mu.Unlock()
	if err == nil {
		err = store.EnsureAgentsDatabase(o.ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	o.store = store
	return o
}

func (o *cowOps) cmd(prefix string) string { return fmt.Sprintf("%s-%d", prefix, o.n.Add(1)) }

func (o *cowOps) mutate(db string, action seam.PalaceMemoryAction, m seam.PalaceMemory, edits ...seam.PalaceMemoryEdit) (int64, error) {
	r, err := o.store.MutateMemory(o.ctx, seam.PalaceMemoryMutation{CommandID: o.cmd(string(action)), Database: db, Action: action, Memory: m, Edits: edits})
	return r.Memory.ID, err
}

func (o *cowOps) save(db, subject, content string) int64 {
	o.t.Helper()
	id, err := o.mutate(db, "save", seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content, Keywords: []string{"k"}})
	if err != nil {
		o.t.Fatalf("save %s: %v", subject, err)
	}
	return id
}

func (o *cowOps) embed(db string, id int64) error {
	_, err := o.store.EmbedMemory(o.ctx, seam.PalaceEmbedRequest{CommandID: o.cmd("embed"), Database: db, MemoryID: id})
	return err
}

func (o *cowOps) graph(db, action string, a, b int64, both bool) error {
	in := seam.PalaceGraphMutation{CommandID: o.cmd(action), Database: db, Action: seam.PalaceGraphAction(action), SourceID: a, TargetID: b, RelationType: "relates_to", Bidirectional: both}
	if action == "link" {
		strength := 0.5
		in.Strength = &strength
	}
	_, err := o.store.MutateGraph(o.ctx, in)
	return err
}

func (o *cowOps) index(owner *IndexService, db, mode string) (seam.PalaceIndexRun, error) {
	return owner.StartIndex(o.ctx, seam.PalaceIndexStart{CommandID: o.cmd("index"), Database: db, Archive: "all", Mode: seam.PalaceIndexMode(mode)})
}

func (o *cowOps) control(owner *IndexService, db, runID, action string) (seam.PalaceIndexRun, error) {
	return owner.ControlIndex(o.ctx, seam.PalaceIndexControl{CommandID: o.cmd(action), Database: db, RunID: runID, Action: seam.PalaceIndexAction(action)})
}

// idle waits until owner has no index worker and no automatic embedding.
func cowIdle(owner *IndexService, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		owner.mu.Lock()
		idle := len(owner.autoActive) == 0 && len(owner.active) == 0
		owner.mu.Unlock()
		if idle {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("index service did not go idle in %s", limit)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// heldViews acquires a view of every database and images what it holds.
func (o *cowOps) heldViews() (map[string]*snapshotData, map[string]*snapshotData) {
	o.t.Helper()
	held, images := map[string]*snapshotData{}, map[string]*snapshotData{}
	for _, name := range cowReviewNames {
		view, err := o.store.AcquireView(o.ctx, name)
		if err != nil {
			o.t.Fatal(err)
		}
		o.t.Cleanup(view.Release)
		held[name] = view.(*storeView).snap
		images[name] = snapshotImage(held[name])
	}
	return held, images
}

// replayExact: the files as a kill leaves them now reopen to exactly each
// published engine (every frame these commits wrote replays exactly).
func (o *cowOps) replayExact() {
	o.t.Helper()
	o.store.ckpt.wg.Wait() // no background checkpoint renames a file mid-copy
	copyDir := crashCopy(o.t, o.dir)
	reopened, err := Open(o.ctx, copyDir, "main", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		o.t.Fatal(err)
	}
	defer reopened.Close()
	for _, name := range cowReviewNames {
		want, _ := publishedNow(o.store, name)
		reopened.mu.Lock()
		got, err := reopened.loadEngineLocked(name)
		reopened.mu.Unlock()
		if err != nil {
			o.t.Fatalf("reopen %s: %v", name, err)
		}
		gotImage, wantImage := snapshotImage(got), snapshotImage(want)
		// createLocked publishes a new database with nil AutoEmbeds and IndexRuns
		// (store.go:198); a load fills them empty. Not a difference.
		ensureSnapshotMaps(gotImage)
		ensureSnapshotMaps(wantImage)
		if field := firstEngineDifference(gotImage, wantImage); field != "" {
			o.t.Fatalf("%s reopens to a different engine than the one published: %s differs", name, field)
		}
	}
}

func TestCOWReviewEveryKindAcrossDatabases(t *testing.T) {
	o := newCOWOps(t, time.Millisecond)
	x1 := o.save("second", "xray", "second database row")
	o.save("second", "yankee", "FAILME second row that never embeds")
	a := o.save("main", "alpha", "alpha bulbasaur")
	b := o.save("main", "beta", fmt.Sprintf("beta cites main:%d and second:%d", a, x1))
	c := o.save("main", "gamma", "gamma charmander")
	d := o.save("main", "delta", "delta squirtle")
	for _, ref := range []MemoryRef{{"main", a}, {"main", c}, {"second", x1}} {
		if err := o.embed(ref.Database, ref.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.graph("main", "link", a, c, true); err != nil {
		t.Fatal(err)
	}
	held, images := o.heldViews()
	watch := armCOWWatch(o.store, cowReviewNames, 3)
	bare := newIndexService(o.ctx, o.store) // no automatic worker: queued jobs stay queued
	var owner *IndexService
	var lastRun string
	edited := "gamma charmander, edited"
	steps := []struct {
		name string
		run  func() error
	}{
		{"save new citing main", func() error {
			_, err := o.mutate("main", "save", seam.PalaceMemory{MemoryType: "note", Subject: "eps", Content: fmt.Sprintf("eps cites main:%d", a)})
			return err
		}},
		{"save dropping citations", func() error {
			_, err := o.mutate("main", "save", seam.PalaceMemory{ID: b, MemoryType: "note", Subject: "beta", Content: "beta cites nothing now"})
			return err
		}},
		{"edit", func() error {
			_, err := o.mutate("main", "edit", seam.PalaceMemory{ID: c}, seam.PalaceMemoryEdit{Search: "gamma charmander", Replace: &edited})
			return err
		}},
		{"copy_forward", func() error { _, err := o.mutate("main", "copy_forward", seam.PalaceMemory{ID: d}); return err }},
		{"Set new + update + Delete on second", func() error {
			m, err := o.store.Set(o.ctx, "second", seam.PalaceMemory{MemoryType: "note", Subject: "set", Content: fmt.Sprintf("set cites second:%d", x1)})
			if err == nil {
				_, err = o.store.Set(o.ctx, "second", seam.PalaceMemory{ID: m.ID, MemoryType: "note", Subject: "set", Content: "set cites nothing"})
			}
			if err == nil {
				err = o.store.Delete(o.ctx, "second", m.ID)
			}
			return err
		}},
		{"embed", func() error { return o.embed("main", d) }},
		{"graph link + unlink", func() error {
			if err := o.graph("main", "link", b, c, true); err != nil {
				return err
			}
			return o.graph("main", "unlink", a, c, true)
		}},
		{"auto settle failed + requeue", func() error {
			published, _ := publishedNow(o.store, "main")
			for id, job := range published.AutoEmbeds {
				if job.State == "queued" {
					if _, err := bare.settleAuto("main", id, job, "failed", "review_failure"); err != nil {
						return err
					}
				}
			}
			_, err := bare.requeueFailedAuto("main")
			return err
		}},
		{"automatic embedding drain", func() error { owner = NewIndexService(o.ctx, o.store); return cowIdle(owner, 20*time.Second) }},
		{"index main all", func() error {
			_, err := o.index(owner, "main", "all")
			return errOr(err, cowIdle(owner, 20*time.Second))
		}},
		{"index second all (failed target)", func() error {
			run, err := o.index(owner, "second", "all")
			lastRun = run.RunID
			return errOr(err, cowIdle(owner, 20*time.Second))
		}},
		{"resume completed_errors", func() error {
			_, err := o.control(owner, "second", lastRun, "resume")
			return errOr(err, cowIdle(owner, 20*time.Second))
		}},
		{"index main repair", func() error {
			_, err := o.index(owner, "main", "repair")
			return errOr(err, cowIdle(owner, 20*time.Second))
		}},
		{"owner loss + resume + stop", func() error {
			run, err := o.index(owner, "main", "all")
			if err != nil {
				return err
			}
			_ = newIndexService(o.ctx, o.store).reconcileDatabase("main") // marks a live run interrupted
			if err := cowIdle(owner, 20*time.Second); err != nil {
				return err
			}
			if _, err := o.control(owner, "main", run.RunID, "resume"); err != nil && !strings.Contains(err.Error(), "finished") {
				return err
			}
			_, _ = o.control(owner, "main", run.RunID, "stop")
			return cowIdle(owner, 20*time.Second)
		}},
		{"memory delete with incident rows", func() error { _, err := o.mutate("main", "delete", seam.PalaceMemory{ID: a}); return err }},
		{"Store.Delete", func() error { return o.store.Delete(o.ctx, "main", c) }},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		for _, name := range cowReviewNames {
			if field := firstEngineDifference(snapshotImage(held[name]), images[name]); field != "" {
				t.Fatalf("%s wrote through the %s engine a view holds: %s", step.name, name, field)
			}
		}
	}
	if owner != nil {
		_ = owner.Close()
	}
	failures, summary := watch.finish()
	t.Log(summary)
	for _, f := range failures {
		t.Error(f)
	}
	if watch.published == 0 || watch.commits["index_reconcile_target"] == 0 || watch.commits["auto_embed_settle"] == 0 {
		t.Fatalf("the watch saw too few copy-on-write commits: %v", watch.commits)
	}
	t.Logf("owner_loss_reconciled=%d index runs settled=%d", strings.Count(o.logs.String(), "owner_loss_reconciled"), watch.commits["index_settle"])
	o.replayExact()
}

func errOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
