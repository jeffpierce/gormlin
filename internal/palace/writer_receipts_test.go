package palace

// Regression checks for the writer stamp and the (principal, command_id)
// receipt key (docs/contracts/palace-face-access.md sections 1 and 2). They pin
// the wire/storage contract: two principals sharing a command_id do not replay
// each other, a retry replays the ORIGINAL stamp, a pre-tracking receipt is
// refused rather than assigned, and a snapshot written before the stamp fields
// existed opens with its edge creator tags intact.

import (
	"context"
	"encoding/gob"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func writerCtx(stamp seam.WriterStamp) context.Context {
	return seam.WithWriter(context.Background(), stamp)
}

var (
	faceCodex  = seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: seam.FacePrincipal("codex"), OperationID: "face-op-1"}
	primeAgent = seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "prime-agent", OperationID: "op-1", UsageAttemptID: "attempt-1", Model: "model-a", Route: "rt/inst"}
)

func saveMutation(command string) seam.PalaceMemoryMutation {
	return seam.PalaceMemoryMutation{CommandID: command, Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "body " + command}}
}

func TestTwoPrincipalsSameCommandIDMakeTwoMemories(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	faceReceipt, err := store.MutateMemory(writerCtx(faceCodex), saveMutation("same-command"))
	if err != nil || faceReceipt.Replayed {
		t.Fatalf("face save = %+v, %v", faceReceipt, err)
	}
	primeReceipt, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("same-command"))
	if err != nil || primeReceipt.Replayed {
		t.Fatalf("a second principal with the same command_id must be a new command: %+v, %v", primeReceipt, err)
	}
	if faceReceipt.Memory.ID == primeReceipt.Memory.ID {
		t.Fatalf("two principals shared one memory %d (cross replay)", faceReceipt.Memory.ID)
	}
	if got := faceReceipt.Memory.WrittenBy; got == nil || got.Label != "face codex" || got.Kind != seam.WriterKindToolFace {
		t.Fatalf("face memory written_by = %+v", got)
	}

	// The same principal retrying after a model change replays the ORIGINAL
	// receipt and stamp.
	changed := primeAgent
	changed.UsageAttemptID, changed.Model = "attempt-2", "model-b"
	replay, err := store.MutateMemory(writerCtx(changed), saveMutation("same-command"))
	if err != nil || !replay.Replayed || replay.Memory.ID != primeReceipt.Memory.ID {
		t.Fatalf("same-principal retry = %+v, %v", replay, err)
	}
	if replay.WrittenBy == nil || replay.WrittenBy.Model != "model-a" || replay.WrittenBy.UsageAttemptID != "attempt-1" {
		t.Fatalf("replay did not carry the original stamp: %+v", replay.WrittenBy)
	}
	read, err := store.ReadMemory(context.Background(), "main", faceReceipt.Memory.ID)
	if err != nil || read.WrittenBy == nil || read.WrittenBy.Principal != "face:codex" {
		t.Fatalf("get written_by = %+v, %v", read.WrittenBy, err)
	}

	// An edit by another principal sets UpdatedBy and keeps CreatedBy.
	edit := saveMutation("edit-1")
	edit.Memory.ID, edit.ExpectedUpdatedAt = faceReceipt.Memory.ID, faceReceipt.Memory.UpdatedAt
	edit.Memory.Content = "edited"
	if _, err := store.MutateMemory(writerCtx(primeAgent), edit); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(context.Background(), "main", faceReceipt.Memory.ID)
	if err != nil || stored.CreatedBy == nil || stored.CreatedBy.Principal != "face:codex" ||
		stored.UpdatedBy == nil || stored.UpdatedBy.Principal != "prime-agent" {
		t.Fatalf("edit stamps: created=%+v updated=%+v err=%v", stored.CreatedBy, stored.UpdatedBy, err)
	}
}

func TestNoStampRecordsHostAPINeverAnAgent(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.MutateMemory(context.Background(), saveMutation("unstamped"))
	if err != nil || receipt.WrittenBy == nil || receipt.WrittenBy.Kind != seam.WriterKindHostAPI || receipt.WrittenBy.Principal != "" {
		t.Fatalf("unstamped save = %+v, %v", receipt.WrittenBy, err)
	}
}

func TestLegacyReceiptIsRefusedNotAssignedOrReexecuted(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(context.Background(), dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("old-command"))
	if err != nil {
		t.Fatal(err)
	}
	// Turn that receipt into what an older build wrote: no Writer, bare key.
	store.mu.Lock()
	engine, _ := store.readExistingEngineLocked("main")
	for key, receipt := range engine.MemoryReceipts {
		delete(engine.MemoryReceipts, key)
		receipt.Writer = nil
		engine.MemoryReceipts[receipt.CommandID] = receipt
	}
	if err := store.saveSnapshotLocked("main"); err != nil {
		t.Fatal(err)
	}
	store.mu.Unlock()
	reopened, err := Open(context.Background(), dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	_, err = reopened.MutateMemory(writerCtx(faceCodex), saveMutation("old-command"))
	typed, ok := err.(seam.TypedError)
	if !ok || !strings.Contains(typed.Message, "before writer tracking") || typed.UnderlyingCause.Type != "legacy_receipt_without_writer" {
		t.Fatalf("legacy command_id was not refused plainly: %v", err)
	}
	page, err := reopened.QueryMemories(context.Background(), seam.PalaceMemoryQuery{Database: "main", Archive: "all"})
	if err != nil || page.Total != 1 || page.Memories[0].ID != first.Memory.ID {
		t.Fatalf("a refused legacy command must not re-execute: %+v, %v", page, err)
	}
	if _, err := reopened.MutateMemory(writerCtx(faceCodex), saveMutation("fresh-command")); err != nil {
		t.Fatalf("a new command_id after the refusal: %v", err)
	}
}

// Probe shapes of the pre-change encoder: Memory and Edge without any writer
// field, written the way an older build wrote them. gob matches by field name.
type preStampMemory struct {
	ID                   int64
	CreatedAt, UpdatedAt time.Time
	MemoryType, Subject  string
	Content              string
	IsArchived           bool
}
type preStampEdge struct {
	SourceID, TargetID int64
	RelationType       string
	Class              int
	Strength           float64
	CreatedAt          time.Time
	CreatedBy          string
	Bidirectional      bool
}
type preStampSnapshot struct {
	Name           string
	Memories       map[int64]*preStampMemory
	NextID         int64
	OutEdges       map[int64][]*preStampEdge
	InEdges        map[int64][]*preStampEdge
	MemoryReceipts map[string]memoryMutationReceipt
}

func TestSnapshotFromBeforeStampsOpensWithEdgeTagsIntact(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	auto := &preStampEdge{SourceID: 1, TargetID: 2, RelationType: "relates_to", Class: int(EdgeClassSimilarity), Strength: .5, CreatedAt: now, CreatedBy: "auto"}
	ref := &preStampEdge{SourceID: 2, TargetID: 1, RelationType: "references", Class: int(EdgeClassCitation), Strength: 1, CreatedAt: now, CreatedBy: "auto-ref"}
	old := preStampSnapshot{Name: "main", NextID: 3,
		Memories: map[int64]*preStampMemory{
			1: {ID: 1, CreatedAt: now, UpdatedAt: now, MemoryType: "note", Subject: "one", Content: "a"},
			2: {ID: 2, CreatedAt: now, UpdatedAt: now, MemoryType: "note", Subject: "two", Content: "b"}},
		OutEdges:       map[int64][]*preStampEdge{1: {auto}, 2: {ref}},
		InEdges:        map[int64][]*preStampEdge{2: {auto}, 1: {ref}},
		MemoryReceipts: map[string]memoryMutationReceipt{"old-cmd": {CommandID: "old-cmd", Database: "main", Action: "save", SavedAt: now.Format(time.RFC3339Nano)}}}
	f, err := os.Create(filepath.Join(dir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(f).Encode(&old); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	var tags []string
	var authored bool
	if err == nil {
		for _, bucket := range engine.OutEdges {
			for _, edge := range bucket {
				tags, authored = append(tags, edge.CreatedBy), authored || edge.AuthoredBy != nil
			}
		}
	}
	store.mu.Unlock()
	if err != nil || len(tags) != 2 || authored {
		t.Fatalf("old edges: tags=%v authored=%v err=%v", tags, authored, err)
	}
	if !(tags[0] == "auto" && tags[1] == "auto-ref" || tags[0] == "auto-ref" && tags[1] == "auto") {
		t.Fatalf("old edge creator tags changed: %v", tags)
	}
	read, err := store.ReadMemory(context.Background(), "main", 1)
	if err != nil || read.WrittenBy == nil || read.WrittenBy.Label != seam.WriterNotRecordedLabel {
		t.Fatalf("legacy row written_by = %+v, %v", read.WrittenBy, err)
	}
	if _, err := store.MutateMemory(writerCtx(faceCodex), saveMutation("old-cmd")); err == nil {
		t.Fatal("a command from before writer tracking was replayed or re-executed")
	}
}

func TestIndexRunIDIsNeverTheCommandID(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.2,0.4,0.6]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	start := seam.PalaceIndexStart{CommandID: "idx-1", Database: "main", Mode: "all"}
	first, err := owner.StartIndex(writerCtx(faceCodex), start)
	if err != nil || first.RunID == "" || first.RunID == "idx-1" {
		t.Fatalf("run id = %q, %v", first.RunID, err)
	}
	second, err := owner.StartIndex(writerCtx(primeAgent), start)
	if err != nil || second.RunID == first.RunID {
		t.Fatalf("a second principal reusing the command_id got run %q (first %q): %v", second.RunID, first.RunID, err)
	}
	again, err := owner.StartIndex(writerCtx(faceCodex), start)
	if err != nil || again.RunID != first.RunID {
		t.Fatalf("the same principal's retry must replay run %q, got %q: %v", first.RunID, again.RunID, err)
	}
}
