package palace

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Eleven memories carry the name computer_use and only the newest is about the
// rest of the question. The name says nothing about which of them is meant, so
// the one the words point at comes first. Before, matches of one name were
// ranked by age and the oldest won.
func TestRecallSharedNameDoesNotRankByAge(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.mu.Lock()
	err = store.createLocked("second", "recall test database")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	const wanted = "virtual display witness"
	for _, database := range []string{"main", "second"} {
		for i := range 11 {
			subject, content := fmt.Sprintf("note %d", i), "computer_use was mentioned here"
			if i == 10 && database == "main" {
				subject, content = wanted, "run the witness on a virtual display instead of computer_use"
			}
			if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("%s-%d", database, i),
				Database: database, Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	options := seam.RecallOptions{Query: "virtual display witness or computer_use", Limit: 10}
	single, err := recallTestService(store).RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: options})
	if err != nil {
		t.Fatal(err)
	}
	many, err := recallTestService(store).RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: options})
	if err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string]seam.PalaceRecallPage{"single": single, "many": many} {
		if got := recallSubjects(page); len(got) == 0 || got[0] != wanted {
			t.Errorf("%s: order = %v, want %q first", name, got, wanted)
		}
	}
}

// A name only one memory carries still identifies it, whatever the other words say.
func TestFusionRareNameKeepsTheWholeVote(t *testing.T) {
	got := FuseRRF(FusionArms{Anchor: []AnchorCandidate{{ID: 1, Rank: 1, Shared: 1}, {ID: 2, Rank: 2, Shared: 4}, {ID: 3, Rank: 3, Shared: 4}}}, 0)
	want := map[int64]float64{1: 1, 2: 0.25, 3: 0.25}
	for _, candidate := range got {
		if candidate.FusionScore != want[candidate.ID] {
			t.Errorf("ID %d score = %v, want %v", candidate.ID, candidate.FusionScore, want[candidate.ID])
		}
	}
}
