//go:build !palacescale

package palace

// walframes_review_concurrency_test.go — walframes review: every journal
// frame kind (save, delete, embed, auto_embed, index_run, and graph since
// gormlin_bugs:582) lands while off-lock size checkpoints run back to back.
// Nothing acknowledged is lost, nothing is applied twice (a delete
// replayed twice would fail the reopen), and the files reopen to exactly the
// published engine. Run it under -race.

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var reviewJournalAppend = regexp.MustCompile(`msg="palace journal" module=palace operation=append database=main command_id=(?:"[^"]*"|\S*) action=(\w+) `)

func TestWalframesReviewAllKindsDuringOffLockCheckpoints(t *testing.T) {
	ctx := context.Background()
	store, dir, logs := stateTestStore(t)
	store.mu.Lock()
	store.ckpt.floor = 1 // a quarter of the snapshot: checkpoints run nearly back to back
	store.mu.Unlock()
	seed := []int64{}
	for i := 0; i < 8; i++ {
		seed = append(seed, engineTestSave(t, store, fmt.Sprintf("seed-%d", i), fmt.Sprintf("seed %d", i), "seed body"))
	}
	var mu sync.Mutex
	saved, deleted, failures := map[int64]bool{}, map[int64]bool{}, []string{}
	fail := func(format string, args ...any) {
		mu.Lock()
		failures = append(failures, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	var wg sync.WaitGroup
	run := func(name string, body func()) {
		wg.Add(1)
		go func() { defer wg.Done(); body() }()
	}
	run("save+embed", func() {
		for i := 0; i < 20; i++ {
			r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("s-%d", i), Database: "main", Action: "save",
				Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("s %d", i), Content: "saved during checkpoints"}})
			if err == nil {
				_, err = store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("se-%d", i), Database: "main", MemoryID: r.Memory.ID})
			}
			if err != nil {
				fail("save+embed %d: %v", i, err)
				continue
			}
			mu.Lock()
			saved[r.Memory.ID] = true
			mu.Unlock()
		}
	})
	run("save+delete", func() {
		for i := 0; i < 15; i++ {
			r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("d-%d", i), Database: "main", Action: "save",
				Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("d %d", i), Content: "deleted during checkpoints"}})
			if err == nil {
				_, err = store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("dd-%d", i), Database: "main", Action: "delete",
					Memory: seam.PalaceMemory{ID: r.Memory.ID}})
			}
			if err != nil {
				fail("save+delete %d: %v", i, err)
				continue
			}
			mu.Lock()
			deleted[r.Memory.ID] = true
			mu.Unlock()
		}
	})
	run("graph", func() {
		strength := 1.0
		for i := 0; i < 6; i++ {
			if _, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("g-%d", i), Database: "main", Action: "link",
				SourceID: seed[i], TargetID: seed[i+1], RelationType: "relates_to", Strength: &strength, Bidirectional: i%3 == 0}); err != nil {
				fail("graph %d: %v", i, err)
			}
			if i%2 == 1 { // unlink frames land too
				if _, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("gu-%d", i), Database: "main", Action: "unlink",
					SourceID: seed[i-1], TargetID: seed[i], RelationType: "relates_to", Bidirectional: (i-1)%3 == 0}); err != nil {
					fail("graph unlink %d: %v", i, err)
				}
			}
		}
	})
	run("auto_embed", func() {
		owner := newIndexService(ctx, store)
		for i := 0; i < 15; i++ {
			published, _ := publishedNow(store, "main")
			for _, id := range seed {
				if job, ok := published.AutoEmbeds[id]; ok && job.State == "queued" {
					if _, err := owner.settleAuto("main", id, job, "failed", "review_failure"); err != nil {
						fail("settle %d: %v", id, err)
					}
					break
				}
			}
			if _, err := owner.requeueFailedAuto("main"); err != nil {
				fail("requeue: %v", err)
			}
		}
	})
	run("index_run", func() {
		if err := engineTestIndexRun(ctx, store); err != nil {
			fail("index run: %v", err)
		}
	})
	wg.Wait()
	store.ckpt.wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("writes failed: %v", failures)
	}
	published, _ := publishedNow(store, "main")
	want := engineImage(t, published)
	for id := range saved {
		if m := want.Memories[id]; m == nil || len(m.Vector) == 0 {
			t.Fatalf("acknowledged save+embed %d is missing or has no vector", id)
		}
	}
	for id := range deleted {
		if want.Memories[id] != nil {
			t.Fatalf("acknowledged delete %d is present", id)
		}
	}
	got, reopenLog := reopenImage(t, crashCopy(t, dir))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the files reopen to a different engine: %s differs", firstEngineDifference(got, want))
	}
	text := logs.String()
	committed := strings.Count(text, `msg="palace checkpoint" module=palace operation=checkpoint database=main trigger=wal_size`)
	t.Logf("saved=%d deleted=%d seq=%d; checkpoint INFO lines: wal_size committed=%d, abandoned=%d (journal_rewritten=%d), graph=%d, failed=%d, unframed_change WARN=%d, reopen ERROR=%d",
		len(saved), len(deleted), want.AppliedWALSequence, committed, strings.Count(text, `msg="palace checkpoint abandoned"`),
		strings.Count(text, "cause=journal_rewritten"), strings.Count(text, "trigger=graph"), strings.Count(text, "palace checkpoint failed"),
		strings.Count(text, "trigger=unframed_change"), strings.Count(reopenLog, "level=ERROR"))
	frames := map[string]int{}
	for _, m := range reviewJournalAppend.FindAllStringSubmatch(text, -1) {
		frames[m[1]]++
	}
	t.Logf("journal appends by action: %v", frames)
	if frames[frameKindAutoEmbed] == 0 || frames[frameKindIndexRun] == 0 || frames["delete"] == 0 || frames[frameKindEmbed] == 0 || frames[frameKindGraph] == 0 {
		t.Fatalf("a frame kind never landed during the checkpoints: %v", frames)
	}
	if strings.Contains(text, "palace checkpoint failed") || strings.Contains(text, "state frame cannot carry") {
		t.Fatalf("a checkpoint failed or a state commit was unframed:\n%s", tail(text, 4000))
	}
}
