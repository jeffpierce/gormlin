package palace

import (
	"context"
	"testing"
)

// Jeff, 2026-12-01 12:53 PT: archived memories must be ignored by the search
// itself, or at least filtered before the top-K is taken. For the whiff that
// means no arm (lexical, exact anchor, dense) and no graph pull-in may spend a
// slot or a byte on an archived memory: eight archived near-duplicates that
// out-match every live memory on all three arms, one of them cited by a live
// hit, must leave every slot to the live memories.
func TestWhiffArchivedMemoriesNeverTakeASlot(t *testing.T) {
	memories := []whiffFixtureMemory{
		{subject: "quartz lantern repair notes", content: "quartz lantern repair QZX-1234 steps; see main:5"},
		{subject: "lantern wick trimming", content: "lantern wick trimming quartz"},
		{subject: "lantern glass cleaning", content: "lantern glass quartz cleaning"},
	}
	for i := 0; i < 8; i++ {
		memories = append(memories, whiffFixtureMemory{subject: "quartz lantern repair notes QZX-1234",
			content: "quartz lantern repair QZX-1234 quartz lantern repair steps archived copy"})
	}
	fixture := newWhiffFixture(t, memories, 20)
	fixture.store.mu.Lock()
	engine, err := fixture.store.readExistingEngineLocked("main")
	if err == nil {
		for id := int64(4); id <= 11; id++ {
			engine.Memories[id].IsArchived = true
		}
		err = fixture.store.saveSnapshotLocked("main")
	}
	fixture.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pipeline := NewWhiffPipeline(WhiffPipelineConfig{Recall: fixture.recall, Source: fixture.store,
		Embedder: NewStoreWhiffEmbedder(fixture.store), Databases: []string{"main"}, Log: fixture.log})
	observation := pipeline.Run(context.Background(), "how do I do the quartz lantern repair from QZX-1234?", "")
	live := map[int64]bool{}
	for _, hit := range observation.Payload.Hits {
		if hit.MemoryID >= 4 && hit.MemoryID <= 11 {
			t.Fatalf("archived memory %d took a whiff slot: %+v", hit.MemoryID, observation.Payload.Hits)
		}
		live[hit.MemoryID] = true
	}
	if !live[1] {
		t.Fatalf("the live match lost its slot: %+v (decisions %+v)", observation.Payload.Hits, observation.Decisions)
	}
	if observation.Payload.TruncatedCount != 0 {
		t.Fatalf("archived memories were counted against the quota: %+v", observation.Payload)
	}
}
