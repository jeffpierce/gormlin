package palace

// engine_published_test.go — regression support for the published-engine
// invariant (gormlin_bugs:580): views and writers now share one decoded engine
// per database, so a mutation that wrote through it would silently change what
// every held view answers. These tests hold a published engine, run every
// mutation kind the Store has, and compare.

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// engineImage is a gob round trip of an engine: an independent copy that a
// later write through the original cannot reach.
func engineImage(t *testing.T, engine *snapshotData) *snapshotData {
	t.Helper()
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(engine); err != nil {
		t.Fatal(err)
	}
	var out snapshotData
	if err := gob.NewDecoder(&buf).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return &out
}

func engineTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.3,0.5,0.7]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func engineTestSave(t *testing.T, store *Store, command, subject, content string) int64 {
	t.Helper()
	receipt, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{CommandID: command, Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content}})
	if err != nil {
		t.Fatalf("save %s: %v", command, err)
	}
	return receipt.Memory.ID
}

func publishedNow(store *Store, database string) (*snapshotData, *publishedEngine) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.engines[database], store.published[database]
}

func TestPublishedEngineIsNeverWrittenByAnyMutation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", fmt.Sprintf("beta body cites main:%d", a))
	c := engineTestSave(t, store, "c", "gamma", "gamma body")
	for _, id := range []int64{a, b, c} {
		if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("embed-%d", id), Database: "main", MemoryID: id}); err != nil {
			t.Fatal(err)
		}
	}
	strength := 1.0
	if _, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "link-ab", Database: "main", Action: "link", SourceID: a, TargetID: b,
		RelationType: "relates_to", Strength: &strength, Bidirectional: true}); err != nil {
		t.Fatal(err)
	}

	published, _ := publishedNow(store, "main")
	want := engineImage(t, published)
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	held := view.Generation()

	edited := "gamma body, edited"
	src := seam.RetainedAnswerSource{PrincipalID: "p", ConversationID: "c", OperationID: "o", MessageID: "m"}
	answer := seam.PalaceAnswerImport{Source: src, Subject: browserAnswerSubject, Content: "an imported answer", ObservedURL: "https://example.com/a"}
	answer.SourceKey, answer.PayloadDigest = answerSourceKey(src), answerPayloadDigest(answer)
	mutate := func(action seam.PalaceMemoryAction, id int64, m seam.PalaceMemory, edits ...seam.PalaceMemoryEdit) error {
		m.ID = id
		_, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("%s-%d-%d", action, id, time.Now().UnixNano()),
			Database: "main", Action: action, Memory: m, Edits: edits})
		return err
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"save new", func() error {
			return mutate("save", 0, seam.PalaceMemory{MemoryType: "note", Subject: "delta", Content: "delta body"})
		}},
		{"save over an embedded memory", func() error {
			return mutate("save", a, seam.PalaceMemory{MemoryType: "note", Subject: "alpha", Content: "alpha body, rewritten"})
		}},
		{"edit", func() error {
			return mutate("edit", c, seam.PalaceMemory{}, seam.PalaceMemoryEdit{Search: "gamma body", Replace: &edited})
		}},
		{"copy_forward", func() error { return mutate("copy_forward", b, seam.PalaceMemory{}) }},
		{"embed", func() error {
			_, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "re-embed-c", Database: "main", MemoryID: c})
			return err
		}},
		{"graph link", func() error {
			_, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "link-bc", Database: "main", Action: "link", SourceID: b, TargetID: c,
				RelationType: "depends_on", Strength: &strength})
			return err
		}},
		{"graph unlink", func() error {
			_, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "unlink-ab", Database: "main", Action: "unlink", SourceID: a, TargetID: b,
				RelationType: "relates_to", Bidirectional: true})
			return err
		}},
		{"set", func() error {
			_, err := store.Set(ctx, "main", seam.PalaceMemory{ID: c, MemoryType: "note", Subject: "gamma", Content: "gamma by Set"})
			return err
		}},
		{"answer import", func() error { _, err := store.ImportAnswer(ctx, "main", answer); return err }},
		{"citation repair", func() error {
			_, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: []string{"main"}, DryRun: false, Confirm: true})
			return err
		}},
		{"index run and automatic embedding", func() error { return engineTestIndexRun(ctx, store) }},
		{"delete through Delete", func() error { return store.Delete(ctx, "main", b) }},
		{"memory delete", func() error { return mutate("delete", a, seam.PalaceMemory{}) }},
	}
	// Each step is checked against the engine published just before it (the
	// one it built its candidate from) and against the first one, which a view
	// still holds.
	for _, step := range steps {
		before, _ := publishedNow(store, "main")
		beforeImage := engineImage(t, before)
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := engineImage(t, before); !reflect.DeepEqual(got, beforeImage) {
			t.Fatalf("%s wrote through the engine published before it", step.name)
		}
		if got := engineImage(t, published); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s wrote through the engine a view holds", step.name)
		}
	}
	if now, _ := publishedNow(store, "main"); now == published {
		t.Fatal("the mutations never published a new engine")
	}
	if view.Generation() != held || view.MemoryCount() != len(want.Memories) {
		t.Fatalf("the held view moved: %+v, %d memories", view.Generation(), view.MemoryCount())
	}
	for id, stored := range want.Memories {
		if got, ok := view.Memory(id); !ok || !reflect.DeepEqual(engineMemoryImage(t, got), engineMemoryImage(t, *stored)) {
			t.Fatalf("the held view's memory %d changed", id)
		}
	}
}

func engineMemoryImage(t *testing.T, memory Memory) *snapshotData {
	return engineImage(t, &snapshotData{Memories: map[int64]*Memory{memory.ID: &memory}})
}

// syncBuffer is a log sink safe for the Store's background writers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// engineTestIndexRun runs one real index run (mode all) and lets the
// automatic-embedding queue drain, both through the Store's own workers.
func engineTestIndexRun(ctx context.Context, store *Store) error {
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	if _, err := owner.StartIndex(ctx, seam.PalaceIndexStart{CommandID: "engine-index", Database: "main", Archive: "all", Mode: "all"}); err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		owner.mu.Lock()
		idle := len(owner.autoActive) == 0 && len(owner.active) == 0
		owner.mu.Unlock()
		if idle {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("index service did not go idle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestFailedPersistLeavesThePublishedEngine: a journal append that cannot
// open the journal publishes nothing and keeps the engine as it was; a
// checkpoint that fails drops the engine, and the next access reloads exactly
// what is on disk (the old state), saying why.
func TestFailedPersistLeavesThePublishedEngine(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var logs syncBuffer
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	first := engineTestSave(t, store, "first", "first", "first body")
	published, record := publishedNow(store, "main")
	want := engineImage(t, published)

	wal := filepath.Join(dir, "main.gob.wal")
	if err := os.Chmod(wal, 0o444); err != nil {
		t.Fatal(err)
	}
	_, saveErr := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "refused", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "second", Content: "second body"}})
	if err := os.Chmod(wal, 0o644); err != nil {
		t.Fatal(err)
	}
	if saveErr == nil || !strings.Contains(saveErr.Error(), "could not be persisted") {
		t.Fatalf("save to a read-only journal = %v", saveErr)
	}
	if now, nowRecord := publishedNow(store, "main"); now != published || nowRecord != record {
		t.Fatal("a failed append replaced the published engine")
	}
	if !reflect.DeepEqual(engineImage(t, published), want) {
		t.Fatal("a failed append wrote through the published engine")
	}
	page, err := store.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: "main"})
	if err != nil || page.Total != 1 {
		t.Fatalf("after the failed append the database has %d memories, %v", page.Total, err)
	}

	// A checkpoint whose snapshot rename fails (simulated: each attempt's temp
	// has its own name, so no pre-made file blocks it; onlock_temp_test.go) drops
	// the engine and the next access reloads the old state from disk, with its
	// cause. (copy_forward still checkpoints; an embed is a frame.)
	errBlocked, unblock := blockCheckpointRename(t)
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "blocked", Database: "main", Action: "copy_forward",
		Memory: seam.PalaceMemory{ID: first}}); err == nil {
		t.Fatal("a copy_forward whose checkpoint could not be written succeeded")
	}
	if !reflect.DeepEqual(engineImage(t, published), want) {
		t.Fatal("a failed checkpoint wrote through the published engine")
	}
	unblock()
	requireNoCheckpointTemps(t, dir)
	read, err := store.ReadMemory(ctx, "main", first)
	if err != nil || read.Content != "first body" {
		t.Fatalf("read after the failed checkpoint = %+v, %v", read, err)
	}
	if !strings.Contains(logs.String(), "palace engine loaded from disk") || !strings.Contains(logs.String(), "cause=journal_uncertain") ||
		!strings.Contains(logs.String(), "palace checkpoint failed") || !strings.Contains(logs.String(), "trigger=copy_forward") {
		t.Fatalf("the reload after the failed checkpoint did not say why:\n%s", logs.String())
	}
	requireCheckpointErrorWith(t, logs.String(), "copy_forward", errBlocked)
	store.mu.Lock()
	reloaded := store.engines["main"]
	store.mu.Unlock()
	if reloaded == published || len(reloaded.Memories) != 1 {
		t.Fatal("the reload did not read the durable state")
	}
}
