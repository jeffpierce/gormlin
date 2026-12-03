//go:build !palacescale

package palace

// engine_review_cow_fail_test.go - cowmaps review (gormlin_bugs:581), attack
// 3: every copy-on-write commit kind whose persist fails (a read-only
// journal, then a torn append) publishes nothing, leaves the engine it read
// unwritten, and leaves the database answering exactly the old engine:
// either still published, or reloaded from disk on the next access.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCOWReviewFailedPersistLeavesTheOldEngine(t *testing.T) {
	o := newCOWOps(t, 0)
	ctx := context.Background()
	a := o.save("main", "alpha", "alpha body")
	b := o.save("main", "beta", fmt.Sprintf("beta cites main:%d", a))
	o.save("main", "foxtrot", "FAILME never embeds")
	auto := NewIndexService(ctx, o.store)
	if _, err := o.index(auto, "main", "all"); err != nil {
		t.Fatal(err)
	}
	if err := cowIdle(auto, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	_ = auto.Close() // no automatic worker from here on: jobs stay as they are
	c := o.save("main", "charlie", "charlie body, queued")
	d := o.save("main", "delta", "delta body, will be a failed job")
	owner := newIndexService(ctx, o.store)
	published, _ := publishedNow(o.store, "main")
	if _, err := owner.settleAuto("main", d, published.AutoEmbeds[d], "failed", "review_failure"); err != nil {
		t.Fatal(err)
	}
	published, _ = publishedNow(o.store, "main")
	var runID string
	for id, run := range published.IndexRuns {
		runID = id
		if run.State != indexStateCompletedErrors {
			t.Fatalf("setup run %s is %s", id, run.State)
		}
	}
	expected := published.IndexRuns[runID].Targets[a].UpdatedAt
	o.heldViews()
	watch := armCOWWatch(o.store, cowReviewNames, 2)
	wal := filepath.Join(o.dir, "main.gob.wal")
	readOnly := func(run func() error) func() error {
		return func() error {
			if err := os.Chmod(wal, 0o444); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(wal, 0o644)
			return run()
		}
	}
	torn := func(action string, run func() error) func() error {
		return func() error {
			o.store.mu.Lock()
			o.store.ckpt.appendFault = func(_, got string, appended []byte) []byte {
				if got == action {
					return appended[:len(appended)/2]
				}
				return nil
			}
			o.store.mu.Unlock()
			defer func() { o.store.mu.Lock(); o.store.ckpt.appendFault = nil; o.store.mu.Unlock() }()
			return run()
		}
	}
	mutate := func(action seam.PalaceMemoryAction, m seam.PalaceMemory) func() error {
		return func() error { _, err := o.mutate("main", action, m); return err }
	}
	embed := func() error { return o.embed("main", b) }
	link := func() error { return o.graph("main", "link", a, b, true) }
	fields := func() error {
		_, err := owner.persistRunFields("main", runID, func(r *indexRun) { r.CurrentMemoryID = a })
		return err
	}
	// A failed index start or resume releases its reservation, which wakes
	// automatic embedding (index_service.go releaseReservation); with a job
	// still queued that embed would land mid-check, so they settle it first.
	settleQueued := func() {
		p, _ := publishedNow(o.store, "main")
		for id, job := range p.AutoEmbeds {
			if job.State == "queued" {
				if _, err := owner.settleAuto("main", id, job, "failed", "review_failure"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"memory save", readOnly(mutate("save", seam.PalaceMemory{MemoryType: "note", Subject: "new", Content: fmt.Sprintf("new cites main:%d", a)}))},
		{"memory edit", readOnly(mutate("save", seam.PalaceMemory{ID: b, MemoryType: "note", Subject: "beta", Content: "beta cites nothing"}))},
		{"memory delete", readOnly(mutate("delete", seam.PalaceMemory{ID: b}))},
		{"Set", readOnly(func() error {
			_, err := o.store.Set(ctx, "main", seam.PalaceMemory{MemoryType: "note", Subject: "set", Content: fmt.Sprintf("set cites main:%d", a)})
			return err
		})},
		{"Store.Delete", readOnly(func() error { return o.store.Delete(ctx, "main", b) })},
		{"embed", readOnly(embed)},
		{"graph link", readOnly(link)},
		{"auto settle", readOnly(func() error {
			p, _ := publishedNow(o.store, "main")
			_, err := owner.settleAuto("main", c, p.AutoEmbeds[c], "failed", "review_failure")
			return err
		})},
		{"auto requeue", readOnly(func() error { _, err := owner.requeueFailedAuto("main"); return err })},
		{"index start", readOnly(func() error { _, err := o.index(owner, "main", "all"); return err })},
		{"index resume", readOnly(func() error { _, err := o.control(owner, "main", runID, "resume"); return err })},
		{"index run fields", readOnly(fields)},
		{"index target", readOnly(func() error {
			_, err := owner.persistTarget("main", runID, a, "failed", "review", "review")
			return err
		})},
		{"index reconcile", readOnly(func() error { _, err := owner.reconcileIndexTarget(ctx, "main", runID, a, expected, true); return err })},
		{"torn embed frame", torn(frameKindEmbed, embed)},
		{"torn graph frame", torn(frameKindGraph, link)},
		{"torn index_run frame", torn(frameKindIndexRun, fields)},
		{"torn save frame", torn("save", mutate("save", seam.PalaceMemory{MemoryType: "note", Subject: "torn", Content: "torn save"}))},
	}
	for _, step := range steps {
		before, record := publishedNow(o.store, "main")
		beforeImage := snapshotImage(before)
		if step.name == "index start" {
			settleQueued()
			before, record = publishedNow(o.store, "main")
			beforeImage = snapshotImage(before)
		}
		err := step.run()
		now, nowRecord := publishedNow(o.store, "main")
		kept := now == before && nowRecord == record
		o.store.mu.Lock()
		current, readErr := o.store.readExistingEngineLocked("main")
		o.store.mu.Unlock()
		if err == nil || readErr != nil {
			t.Errorf("%s: err=%v (want a persist failure), read after=%v", step.name, err, readErr)
			continue
		}
		if field := firstEngineDifference(snapshotImage(before), beforeImage); field != "" {
			t.Errorf("failed %s wrote the engine it read: %s", step.name, field)
		}
		if field := firstEngineDifference(snapshotImage(current), beforeImage); field != "" {
			t.Errorf("after failed %s the database is not the old engine: %s", step.name, field)
		}
		t.Logf("%-22s old engine still published=%v (else dropped and reloaded equal); err=%v", step.name, kept, err)
	}
	failures, summary := watch.finish()
	t.Log(summary)
	for _, f := range failures {
		t.Error(f)
	}
	_ = owner.Close()
	o.replayExact()
}
