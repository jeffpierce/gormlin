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

// Kit's three cases on PR #169: how common a name is, which name a memory is
// kept for and which kind of match it is are all decided over every database.
func TestGlobalAnchorsAreChosenAfterTheDatabasesAreJoined(t *testing.T) {
	symbol := func(name string) anchorIdentity { return anchorIdentity{Kind: AnchorKindSymbol, Normalized: name} }
	ids := func(from, to int64) []int64 {
		var out []int64
		for id := from; id <= to; id++ {
			out = append(out, id)
		}
		return out
	}
	rank := func(locals ...recallLocal) map[recallGlobalKey]AnchorCandidate {
		for i := range locals {
			locals[i].pool = map[int64]Memory{}
			for _, match := range locals[i].anchor {
				for _, id := range match.ids {
					locals[i].pool[id] = Memory{ID: id}
				}
			}
		}
		synthetic, back := recallSyntheticIDs(locals)
		out := map[recallGlobalKey]AnchorCandidate{}
		for _, candidate := range recallGlobalArms(locals, synthetic, 1000).Anchor {
			out[back[candidate.ID]] = candidate
		}
		return out
	}
	// Every holder in a also carries a rarer name; b's lone holder still shares the name with all of them.
	got := rank(recallLocal{database: "a", anchor: []anchorMatch{{symbol("shared_name"), ids(1, 99)}, {symbol("first_name"), ids(1, 50)}, {symbol("other_name"), ids(51, 99)}}},
		recallLocal{database: "b", anchor: []anchorMatch{{symbol("shared_name"), ids(1, 1)}}})
	if shared := got[recallGlobalKey{"b", 1}].Shared; shared != 100 {
		t.Errorf("a name 100 memories carry counts as shared by %d", shared)
	}
	// The name that is rarest in a is common in b, so the memory is kept for its other one.
	got = rank(recallLocal{database: "a", anchor: []anchorMatch{{symbol("rare_here"), ids(1, 1)}, {symbol("rare_overall"), ids(1, 2)}}},
		recallLocal{database: "b", anchor: []anchorMatch{{symbol("rare_here"), ids(1, 100)}}})
	if shared := got[recallGlobalKey{"a", 1}].Shared; shared != 2 {
		t.Errorf("the memory is kept for a name shared by %d, want 2", shared)
	}
	// One spelling, two kinds of match.
	got = rank(recallLocal{database: "a", anchor: []anchorMatch{{symbol("computer_use"), ids(1, 1)}}},
		recallLocal{database: "b", anchor: []anchorMatch{{anchorIdentity{Kind: AnchorKindQuotedError, Normalized: "computer_use"}, ids(1, 100)}}})
	if shared := got[recallGlobalKey{"a", 1}].Shared; shared != 1 {
		t.Errorf("a unique symbol counts as shared by %d", shared)
	}
}
