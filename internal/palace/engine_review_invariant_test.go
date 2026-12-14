package palace

// engine_review_invariant_test.go — the reviewer's independent check of the
// published-engine invariant (gormlin_bugs:580, engine_review). Every published
// engine of every database is held by a view and gob-imaged; reader goroutines
// walk every byte those engines (and each newly published one) reach while the
// main goroutine runs every writer and every reader surface the Store has. Run
// under -race, a single write through a published engine, *Memory, *Edge, map
// or slice is a reported race; without -race the images still must match.

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewPublishedEnginesSurviveEveryWriterAndReader(t *testing.T) {
	ctx := context.Background()
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	store.mu.Lock()
	err = store.createLocked("second", "review")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	names := []string{"main", "second", AgentsDatabase}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	save := func(db, subject, content string, keywords ...string) int64 {
		t.Helper()
		r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("seed-%s-%d", db, time.Now().UnixNano()), Database: db,
			Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content, Keywords: keywords, Tags: []string{"t1", "t2", "t3"}}})
		must("save "+subject, err)
		return r.Memory.ID
	}
	x := save("second", "xray", "second database row", "k")
	a := save("main", "alpha", "alpha pokedex bulbasaur grass", "k1", "k2", "k3", "k4", "k5")
	b := save("main", "beta", fmt.Sprintf("beta cites main:%d and second:%d", a, x), "k1")
	c := save("main", "gamma", "gamma charmander fire")
	blank, err := store.Set(ctx, "main", seam.PalaceMemory{MemoryType: "note", Content: "a memory with no subject for repair_subjects"})
	must("blank", err)
	for _, ref := range []MemoryRef{{"main", a}, {"main", b}, {"main", c}, {"second", x}} {
		_, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("seed-embed-%s-%d", ref.Database, ref.ID), Database: ref.Database, MemoryID: ref.ID})
		must("embed", err)
	}
	strength := 0.7
	_, err = store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "seed-link", Database: "main", Action: "link", SourceID: a, TargetID: c, RelationType: "relates_to", Strength: &strength, Bidirectional: true})
	must("seed link", err)
	const agentID = "agent:review:main"
	_, _, err = store.SaveAgentEntries(ctx, seam.PalaceMemory{MemoryType: "agent_def", Subject: agentID, Content: "name: \"Review\"\nenabled: true\nstanding: true\n"},
		map[string]string{"soul": fmt.Sprintf("soul cites main:%d", a)}, "")
	must("agent entries", err)

	// Hold a view of every database and image what each one holds.
	held, images := map[string]*snapshotData{}, map[string]*snapshotData{}
	generations := map[string]Generation{}
	for _, name := range names {
		view, err := store.AcquireView(ctx, name)
		must("view "+name, err)
		defer view.Release()
		held[name], generations[name], images[name] = view.(*storeView).snap, view.Generation(), engineImage(t, view.(*storeView).snap)
	}

	stop := make(chan struct{})
	var readers sync.WaitGroup
	var walked float64
	var walkedMu sync.Mutex
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			local := 0.0
			for {
				select {
				case <-stop:
					walkedMu.Lock()
					walked += local
					walkedMu.Unlock()
					return
				default:
				}
				for _, name := range names {
					local += reviewWalk(held[name])
					if view, err := store.AcquireView(ctx, name); err == nil {
						local += reviewWalk(view.(*storeView).snap)
						view.Release()
					}
				}
			}
		}()
	}

	authority := NewAuthorityProjection(store, log)
	recall := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	whiff := NewWhiffPipeline(WhiffPipelineConfig{Recall: recall, Source: store, Databases: []string{"main", "second"}, Embedder: NewStoreWhiffEmbedder(store), Log: log})
	citations := NewCitationsService(store, log)
	maintenance := NewMaintenanceService(store, authority, nil, log)
	edited := "gamma charmander fire, edited"
	src := seam.RetainedAnswerSource{PrincipalID: "p", ConversationID: "c", OperationID: "o", MessageID: "m"}
	answer := seam.PalaceAnswerImport{Source: src, Subject: browserAnswerSubject, Content: "an imported answer", ObservedURL: "https://example.com/a"}
	answer.SourceKey, answer.PayloadDigest = answerSourceKey(src), answerPayloadDigest(answer)
	mutate := func(action seam.PalaceMemoryAction, id int64, m seam.PalaceMemory, edits ...seam.PalaceMemoryEdit) error {
		m.ID = id
		_, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("%s-%d-%d", action, id, time.Now().UnixNano()), Database: "main", Action: action, Memory: m, Edits: edits})
		return err
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"recall single", func() error {
			_, err := recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: seam.RecallOptions{Query: "bulbasaur grass", Limit: 5}})
			return err
		}},
		{"recall many", func() error {
			_, err := recall.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: seam.RecallOptions{Query: "second database charmander", Limit: 5}})
			return err
		}},
		{"whiff", func() error {
			_, err := whiff.Whiff(ctx, "tell me about bulbasaur and charmander in the pokedex")
			return err
		}},
		{"graph query", func() error {
			_, err := store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "main", MemoryID: a, Direction: seam.PalaceGraphBoth, Limit: 10})
			return err
		}},
		{"citations", func() error {
			for _, action := range []string{"forward", "backlinks", "stats", "drift"} {
				if _, err := citations.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: action, Databases: []string{"main", "second", AgentsDatabase}, Database: "main", MemoryID: b}); err != nil {
					return fmt.Errorf("%s: %w", action, err)
				}
			}
			return nil
		}},
		{"maintenance audit", func() error {
			_, err := maintenance.AuditPalace(ctx, seam.PalaceMaintenanceAuditQuery{Database: "main", IncludeRows: true})
			return err
		}},
		{"semantic search", func() error {
			_, err := store.SearchMemories(ctx, seam.PalaceSemanticQuery{Database: "main", Text: "grass", Archive: seam.PalaceArchiveActive, Limit: 5})
			return err
		}},
		{"query/read/recent", func() error {
			if _, err := store.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: "main"}); err != nil {
				return err
			}
			if _, err := store.ReadMemory(ctx, "main", a); err != nil {
				return err
			}
			_, err := store.Recent(ctx, "main", 10)
			return err
		}},
		{"save new", func() error {
			return mutate("save", 0, seam.PalaceMemory{MemoryType: "note", Subject: "delta", Content: "delta body"})
		}},
		{"save over embedded", func() error {
			return mutate("save", a, seam.PalaceMemory{MemoryType: "note", Subject: "alpha", Content: "alpha rewritten", Keywords: []string{"k9"}})
		}},
		{"edit", func() error {
			return mutate("edit", c, seam.PalaceMemory{}, seam.PalaceMemoryEdit{Search: "gamma charmander fire", Replace: &edited})
		}},
		{"copy_forward", func() error { return mutate("copy_forward", b, seam.PalaceMemory{}) }},
		{"embed", func() error {
			_, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "review-re-embed", Database: "main", MemoryID: c})
			return err
		}},
		{"graph link", func() error {
			_, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "review-link", Database: "main", Action: "link", SourceID: b, TargetID: c, RelationType: "depends_on", Strength: &strength})
			return err
		}},
		{"graph unlink", func() error {
			_, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "review-unlink", Database: "main", Action: "unlink", SourceID: a, TargetID: c, RelationType: "relates_to", Bidirectional: true})
			return err
		}},
		{"crosslink link+unlink", func() error {
			link := seam.PalaceCrosslinkMutation{CommandID: "review-xl", Action: "link", SourceDB: "main", SourceID: a, TargetDB: "second", TargetID: x, RelationType: "relates_to", Strength: &strength}
			if _, err := store.MutateCrosslink(ctx, link); err != nil {
				return err
			}
			link.CommandID, link.Action, link.Strength = "review-xl-un", "unlink", nil
			_, err := store.MutateCrosslink(ctx, link)
			return err
		}},
		{"set + Delete", func() error {
			if _, err := store.Set(ctx, "main", seam.PalaceMemory{ID: c, MemoryType: "note", Subject: "gamma", Content: "gamma by Set"}); err != nil {
				return err
			}
			return store.Delete(ctx, "main", b)
		}},
		{"answer import", func() error { _, err := store.ImportAnswer(ctx, "main", answer); return err }},
		{"maintenance repair_subjects", func() error {
			_, err := maintenance.RepairPalace(ctx, seam.PalaceMaintenanceRepairRequest{Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects, IDs: []int64{blank.ID}})
			return err
		}},
		{"citation repair", func() error {
			_, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: names, DryRun: false, Confirm: true})
			return err
		}},
		{"agent archive+unarchive", func() error {
			if _, err := store.ArchiveStandingAgent(ctx, agentID); err != nil {
				return err
			}
			_, err := store.UnarchiveStandingAgent(ctx, agentID)
			return err
		}},
		{"index run + auto-embed drain", func() error { return engineTestIndexRun(ctx, store) }},
		{"memory delete", func() error { return mutate("delete", a, seam.PalaceMemory{}) }},
		{"recall after writes", func() error {
			_, err := recall.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: seam.RecallOptions{Query: "delta body", Limit: 5}})
			return err
		}},
	}
	for _, step := range steps {
		logMark := len(logs.String())
		before := reviewPublished(store, names)
		beforeImages := map[string]*snapshotData{}
		for name, snap := range before {
			beforeImages[name] = engineImage(t, snap)
		}
		must(step.name, step.run())
		after, moved := reviewPublished(store, names), []string{}
		for _, name := range names {
			if after[name] != before[name] {
				moved = append(moved, name)
			}
		}
		t.Logf("step %-28s published: %v", step.name, moved)
		for _, line := range strings.Split(logs.String()[logMark:], "\n") {
			if strings.Contains(line, "operation=engine_") || strings.Contains(line, "uncertain") || strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") {
				t.Logf("    %s", line)
			}
		}
		for name, snap := range before {
			if !reflect.DeepEqual(engineImage(t, snap), beforeImages[name]) {
				t.Errorf("%s wrote through %s's engine published before it", step.name, name)
			}
		}
		for _, name := range names {
			if !reflect.DeepEqual(engineImage(t, held[name]), images[name]) {
				t.Fatalf("%s wrote through the %s engine a view holds", step.name, name)
			}
		}
	}
	close(stop)
	readers.Wait()
	for _, name := range names {
		if now := reviewPublished(store, names)[name]; name == "main" && now == held[name] {
			t.Fatal("main never published a new engine; the test exercised nothing")
		}
		if got, err := store.CurrentGeneration(ctx, name); err != nil || (name == "main" && got.Digest == generations[name].Digest) {
			t.Fatalf("%s generation after the writes = %+v (%v), held %+v", name, got, err, generations[name])
		}
	}
	t.Logf("readers walked checksum %.0f; log bytes %d", walked, len(logs.String()))
}
