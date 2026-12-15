package palace

// engine_review_generation_test.go — the reviewer's check of Generation
// semantics and of explicit recall's retained corpus (engine_review item 4 and
// Prime's steer A). A long-lived RecallService, which now reuses a corpus per
// Generation and selection, must answer exactly what a brand-new service (no
// retained corpus at all) answers, in every archive mode and authority intent,
// after every kind of write.

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewRetainedCorpusMatchesAFreshServiceAfterEveryWrite(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.mu.Lock()
	err = store.createLocked("second", "review")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	save := func(db string, m seam.PalaceMemory) int64 {
		t.Helper()
		n++
		if m.MemoryType == "" {
			m.MemoryType = "note"
		}
		r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("gen-%d", n), Database: db, Action: "save", Memory: m})
		if err != nil {
			t.Fatalf("save %q: %v", m.Subject, err)
		}
		return r.Memory.ID
	}
	newService := func() *RecallService {
		authority := NewAuthorityProjection(store, log)
		return NewRecallService(store, nil, authority, authority, log)
	}
	longLived := newService()
	modes := []seam.RecallOptions{
		{Archive: "active", AuthorityIntent: "current"}, {Archive: "all", AuthorityIntent: "current"},
		{Archive: "archived", AuthorityIntent: "current"}, {Archive: "active", AuthorityIntent: "historical"},
		{Archive: "all", AuthorityIntent: "historical"}, {Archive: "active"},
	}
	answer := func(service *RecallService, opts seam.RecallOptions, many bool) []string {
		t.Helper()
		var page seam.PalaceRecallPage
		var err error
		if many {
			page, err = service.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: opts})
		} else {
			page, err = service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: opts})
		}
		if err != nil {
			t.Fatalf("recall %+v: %v", opts, err)
		}
		out := []string{}
		for _, item := range page.Results {
			out = append(out, fmt.Sprintf("%s:%d %s %.6f", item.Database, item.Memory.ID, item.Memory.Subject, item.Score))
		}
		return out
	}
	check := func(stage string, query string, mustSee string) {
		t.Helper()
		fresh := newService()
		seen := false
		for _, mode := range modes {
			for _, many := range []bool{false, true} {
				opts := mode
				opts.Query, opts.Limit = query, 20
				got, want := answer(longLived, opts, many), answer(fresh, opts, many)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: retained corpus answered %+v many=%v differently from a fresh service:\n got  %v\n want %v", stage, mode, many, got, want)
				}
				for _, row := range got {
					if mustSee != "" && strings.Contains(row, mustSee) {
						seen = true
					}
				}
			}
		}
		if mustSee != "" && !seen {
			t.Fatalf("%s: %q never appeared in any mode; active/current single = %v", stage, mustSee,
				answer(fresh, seam.RecallOptions{Query: query, Limit: 20}, false))
		}
	}

	old := save("main", seam.PalaceMemory{Subject: "bulbasaur seed pokemon", Content: "grass starter from kanto"})
	save("main", seam.PalaceMemory{Subject: "bulbasaur archived note", Content: "an archived bulbasaur fact", Archived: true})
	save("second", seam.PalaceMemory{Subject: "bulbasaur in the second palace", Content: "bulbasaur second database"})
	g1, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := store.AcquireView(ctx, "main")
	v2, _ := store.AcquireView(ctx, "main")
	if v1.Generation() != v2.Generation() || v1.Generation() != g1 {
		t.Fatalf("two views with no write between differ: %+v %+v %+v", v1.Generation(), v2.Generation(), g1)
	}
	v1.Release()
	v2.Release()
	check("seeded", "bulbasaur", "bulbasaur seed pokemon")

	save("main", seam.PalaceMemory{Subject: "bulbasaur evolution ivysaur", Content: "bulbasaur evolves into ivysaur"})
	if g2, _ := store.CurrentGeneration(ctx, "main"); g2.Digest == g1.Digest || g2.Sequence <= g1.Sequence {
		t.Fatalf("a save did not move the Generation: %+v -> %+v", g1, g2)
	}
	check("after a matching save", "bulbasaur", "bulbasaur evolution ivysaur")

	edit := "venusaur is the final form"
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "gen-edit", Database: "main", Action: "edit",
		Memory: seam.PalaceMemory{ID: old}, Edits: []seam.PalaceMemoryEdit{{Search: "grass starter from kanto", Replace: &edit}}}); err != nil {
		t.Fatal(err)
	}
	check("after an edit adds a term", "bulbasaur venusaur final form", "bulbasaur seed pokemon")

	save("main", seam.PalaceMemory{ID: old, Subject: "bulbasaur seed pokemon", Content: edit, Archived: true})
	check("after archiving", "bulbasaur venusaur", "")

	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "gen-copy", Database: "main", Action: "copy_forward", Memory: seam.PalaceMemory{ID: old}}); err != nil {
		t.Fatal(err)
	}
	check("after copy_forward (supersedes)", "bulbasaur venusaur", "")

	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "gen-delete", Database: "main", Action: "delete", Memory: seam.PalaceMemory{ID: old}}); err != nil {
		t.Fatal(err)
	}
	check("after delete", "bulbasaur venusaur", "")

	longLived.corpora.mu.Lock()
	slots := len(longLived.corpora.slots)
	longLived.corpora.mu.Unlock()
	t.Logf("retained corpus slots after %d modes over 2 databases: %d (bound %d)", len(modes), slots, recallCorpusSharedMaxSlots)
}
