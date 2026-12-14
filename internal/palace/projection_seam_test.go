package palace

// projection_seam_test.go — targeted regression support for two things that
// would be expensive to get wrong and are not yet reachable from an operator
// surface: the Generation/View behavior the whole projection seam rests on, and
// the durability of the MaintenanceReceipts family the Store holds.
// It is not the witness; it is what kept the durable catalog honest while the
// consumers are still being ported.

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestProjectionViewGenerationAndRelease(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	names, err := store.DatabaseNames(ctx)
	if err != nil || len(names) != 1 || names[0] != "main" {
		t.Fatalf("DatabaseNames = %v, %v", names, err)
	}
	if _, err := store.AcquireView(ctx, "absent"); err == nil {
		t.Fatal("an uncatalogued database returned a view instead of projection_unavailable")
	}

	first, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := store.CurrentGeneration(ctx, "main")
	if err != nil || repeat != first {
		t.Fatalf("unchanged bytes produced a second Generation: %+v then %+v (%v)", first, repeat, err)
	}

	for i := 1; i <= 3; i++ {
		save := seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("save-%d", i), Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("subject %d", i), Content: "content"}}
		if _, err := store.MutateMemory(ctx, save); err != nil {
			t.Fatal(err)
		}
	}
	next, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if next.Digest == first.Digest || next.Sequence <= first.Sequence {
		t.Fatalf("mutations did not advance the Generation: %+v then %+v", first, next)
	}

	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if view.Generation() != next || view.Database() != "main" {
		t.Fatalf("view stamp = %+v, want %+v", view.Generation(), next)
	}
	if view.MemoryCount() != 3 {
		t.Fatalf("view memory count = %d, want 3", view.MemoryCount())
	}
	ids := view.MemoryIDs()
	for i := 1; i < len(ids); i++ {
		if ids[i-1] >= ids[i] {
			t.Fatalf("memory ids are not ascending: %v", ids)
		}
	}
	ids[0] = 9999
	if again := view.MemoryIDs(); again[0] == 9999 {
		t.Fatal("MemoryIDs handed out the view's own slice")
	}
	walked := make([]int64, 0, 3)
	if err := view.EachMemory(ctx, func(memory Memory) bool {
		walked = append(walked, memory.ID)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if len(walked) != 3 || walked[0] > walked[1] || walked[1] > walked[2] {
		t.Fatalf("EachMemory order = %v", walked)
	}

	cohorts, err := view.VectorCohorts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cohorts) != 1 || cohorts[0].Cohort != (VectorCohort{}) || cohorts[0].Memories != 3 {
		t.Fatalf("uncovered population = %+v, want three under the zero cohort", cohorts)
	}
	if err := view.EachVector(ctx, VectorCohort{Model: "m"}, func(int64, []float32, bool) bool { return true }); err == nil {
		t.Fatal("an incomplete cohort was accepted")
	}

	// A view keeps answering for its own Generation after a later publish, and
	// stops answering at all once released.
	drop := seam.PalaceMemoryMutation{CommandID: "save-4", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "subject 4", Content: "content"}}
	if _, err := store.MutateMemory(ctx, drop); err != nil {
		t.Fatal(err)
	}
	if view.MemoryCount() != 3 || view.Generation() != next {
		t.Fatal("a later publish changed what an acquired view answers")
	}
	view.Release()
	view.Release()
	err = view.EachMemory(ctx, func(Memory) bool { return true })
	typed, ok := err.(seam.TypedError)
	if !ok || typed.UnderlyingCause.Type != CauseProjectionViewReleased {
		t.Fatalf("read after release = %v, want cause %s", err, CauseProjectionViewReleased)
	}
	if view.MemoryCount() != 0 || view.MemoryIDs() != nil {
		t.Fatal("a released view still served memory state")
	}
}

func TestProjectionViewSetIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	if _, err := store.AcquireViews(ctx, nil); err == nil {
		t.Fatal("an empty view set was accepted")
	}
	if _, err := store.AcquireViews(ctx, []string{"main", "main"}); err == nil {
		t.Fatal("a duplicated database was accepted")
	}
	tooMany := make([]string, 0, ProjectionMaxViewSetDatabases+1)
	for i := 0; i <= ProjectionMaxViewSetDatabases; i++ {
		tooMany = append(tooMany, fmt.Sprintf("db-%d", i))
	}
	if _, err := store.AcquireViews(ctx, tooMany); err == nil {
		t.Fatal("a view set over the database bound was accepted")
	}
	if _, err := store.AcquireViews(ctx, []string{"main", "absent"}); err == nil {
		t.Fatal("a partially available view set was accepted")
	}
	set, err := store.AcquireViews(ctx, []string{"main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Databases(); len(got) != 1 || got[0] != "main" {
		t.Fatalf("set databases = %v", got)
	}
	if generations := set.Generations(); len(generations) != 1 || generations[0].Database != "main" {
		t.Fatalf("set generations = %+v", generations)
	}
	member, ok := set.View("main")
	if !ok || member.MemoryCount() != 0 {
		t.Fatalf("set member = %v, %v", member, ok)
	}
	set.Release()
	if _, ok := set.View("main"); ok {
		t.Fatal("a released set still handed out a member")
	}
}
