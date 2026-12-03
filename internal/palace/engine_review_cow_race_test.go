//go:build !palacescale

package palace

// engine_review_cow_race_test.go - cowmaps review (gormlin_bugs:581), attack
// 2: index runs (progress steps, reconcile of rows changed or deleted under
// them, failed targets, stop, resume, owner loss, repair) race saves, edits,
// deletes, copy_forward, Set/Delete, direct embeds, automatic embedding,
// settle/requeue and graph frames on two databases while size checkpoints
// run off the lock, views are held, and cowWatch images every engine. After
// it, every image still matches and the files a kill leaves reopen to
// exactly the published engines. Run under -race -count=5.

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCOWReviewIndexRunsRaceEveryWriter(t *testing.T) {
	o := newCOWOps(t, time.Millisecond)
	o.store.mu.Lock()
	o.store.ckpt.floor = 128 << 10 // size checkpoints fold the journal during the run
	o.store.mu.Unlock()
	var rows []int64
	for i := 0; i < 40; i++ {
		content := fmt.Sprintf("entry %d of the race", i)
		if i%7 == 3 {
			content = "FAILME " + content
		}
		if i%5 == 4 {
			content += fmt.Sprintf(" cites main:%d", rows[i-1])
		}
		rows = append(rows, o.save("main", fmt.Sprintf("m%d", i), content))
	}
	var seconds []int64
	for i := 0; i < 12; i++ {
		seconds = append(seconds, o.save("second", fmt.Sprintf("s%d", i), fmt.Sprintf("second %d cites main:%d", i, rows[i])))
	}
	held, images := o.heldViews()
	watch := armCOWWatch(o.store, cowReviewNames, 4)
	owner := NewIndexService(o.ctx, o.store)
	bare := newIndexService(o.ctx, o.store)
	var badMu sync.Mutex
	var bad []string
	var benign atomic.Int64
	check := func(what string, err error) {
		if err == nil {
			return
		}
		if msg := err.Error(); strings.Contains(msg, "could not be persisted") || strings.Contains(msg, "uncertain") ||
			strings.Contains(msg, "did not go idle") || strings.Contains(msg, "differs") {
			badMu.Lock()
			bad = append(bad, what+": "+msg)
			badMu.Unlock()
			return
		}
		benign.Add(1) // a deleted row, a missing edge, a run already live: refusals, not faults
	}
	var wg sync.WaitGroup
	run := func(body func()) {
		wg.Add(1)
		go func() { defer wg.Done(); body() }()
	}
	run(func() { // index runs: stop, resume, a second database, repair
		r, err := o.index(owner, "main", "all")
		check("index main", err)
		time.Sleep(15 * time.Millisecond)
		_, err = o.control(owner, "main", r.RunID, "stop")
		check("stop", err)
		check("idle", cowIdle(owner, 60*time.Second))
		_, err = o.control(owner, "main", r.RunID, "resume")
		check("resume", err)
		check("idle", cowIdle(owner, 60*time.Second))
		_, err = o.index(owner, "second", "all")
		check("index second", err)
		check("idle", cowIdle(owner, 60*time.Second))
		_, err = o.index(owner, "main", "repair")
		check("index repair", err)
	})
	run(func() { // owner loss: another service settles live runs it does not own
		other := newIndexService(o.ctx, o.store)
		for i := 0; i < 6; i++ {
			time.Sleep(25 * time.Millisecond)
			check("owner loss", other.reconcileDatabase("main"))
		}
	})
	run(func() { // writes to the rows the runs are indexing
		for i := 0; i < 36; i++ {
			id := rows[(i*3)%len(rows)]
			var err error
			switch i % 6 {
			case 0, 1:
				_, err = o.mutate("main", "save", seam.PalaceMemory{ID: id, MemoryType: "note", Subject: fmt.Sprintf("upd %d", i),
					Content: fmt.Sprintf("updated %d cites main:%d", i, rows[(i+1)%len(rows)])})
			case 2:
				_, err = o.mutate("main", "save", seam.PalaceMemory{MemoryType: "note", Subject: "new", Content: fmt.Sprintf("new %d cites second:%d", i, seconds[i%len(seconds)])})
			case 3:
				_, err = o.mutate("main", "delete", seam.PalaceMemory{ID: id})
			case 4:
				_, err = o.mutate("main", "copy_forward", seam.PalaceMemory{ID: id})
			case 5:
				err = o.store.Delete(o.ctx, "main", rows[(i*7+1)%len(rows)])
			}
			check(fmt.Sprintf("write %d", i), err)
		}
	})
	run(func() { // direct embeds
		for i := 0; i < 30; i++ {
			check("embed main", o.embed("main", rows[(i*5)%len(rows)]))
			check("embed second", o.embed("second", seconds[i%len(seconds)]))
		}
	})
	run(func() { // graph frames
		for i := 1; i < 20; i++ {
			check("link", o.graph("main", "link", rows[i], rows[i+1], i%2 == 0))
			if i%3 == 2 {
				check("unlink", o.graph("main", "unlink", rows[i-1], rows[i], (i-1)%2 == 0))
			}
		}
	})
	run(func() { // Set and Delete on the second database
		for i := 0; i < 15; i++ {
			m, err := o.store.Set(o.ctx, "second", seam.PalaceMemory{MemoryType: "note", Subject: "set", Content: fmt.Sprintf("set %d cites second:%d", i, seconds[i%len(seconds)])})
			check("Set", err)
			if err == nil && i%2 == 0 {
				check("Delete", o.store.Delete(o.ctx, "second", m.ID))
			}
		}
	})
	run(func() { // automatic jobs settled failed and requeued under the worker
		for i := 0; i < 15; i++ {
			published, _ := publishedNow(o.store, "main")
			for id, job := range published.AutoEmbeds {
				if job.State == "queued" {
					_, err := bare.settleAuto("main", id, job, "failed", "review_failure")
					check("settle", err)
					break
				}
			}
			_, err := bare.requeueFailedAuto("main")
			check("requeue", err)
			time.Sleep(2 * time.Millisecond)
		}
	})
	wg.Wait()
	check("final idle", cowIdle(owner, 60*time.Second))
	_ = owner.Close()
	_ = bare.Close()
	failures, summary := watch.finish()
	t.Log(summary)
	text := o.logs.String()
	t.Logf("benign refusals=%d reconcile deleted=%d requeued=%d owner_loss_reconciled=%d wal_size checkpoints=%d abandoned=%d",
		benign.Load(), strings.Count(text, "outcome=deleted"), strings.Count(text, "requeued_current_revision"),
		strings.Count(text, "owner_loss_reconciled"), strings.Count(text, "trigger=wal_size"), strings.Count(text, "palace checkpoint abandoned"))
	for _, f := range append(failures, bad...) {
		t.Error(f)
	}
	for _, name := range cowReviewNames {
		if field := firstEngineDifference(snapshotImage(held[name]), images[name]); field != "" {
			t.Errorf("the %s engine a view holds changed: %s", name, field)
		}
	}
	if strings.Contains(text, "state frame cannot carry") || strings.Contains(text, "palace checkpoint failed") {
		t.Errorf("a commit was unframed or a checkpoint failed:\n%s", tail(text, 3000))
	}
	for _, op := range []string{"index_reconcile_target", "index_persist_run", "embed_commit", "graph_mutation", "memory_save", "auto_embed_requeue"} {
		if watch.commits[op] == 0 {
			t.Errorf("no %s commit published during the race: %v", op, watch.commits)
		}
	}
	o.replayExact()
}
