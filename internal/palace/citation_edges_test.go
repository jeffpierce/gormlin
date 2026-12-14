package palace

// citation_edges_test.go - regression cover for stored citation edges on the
// real store in a temp data dir: memory writes keep "references" citation
// rows (graph rows same-database, crosslinks across databases) in step, never
// touching manual rows; a cited database that cannot be read leaves the edge
// pending and the retry lands it. On 8fb904675 no write stored any of these.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func citationEdgeStore(t *testing.T, log *slog.Logger) (context.Context, *Store, string) {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	dir := t.TempDir()
	store, err := Open(ctx, dir, "prime", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() }) // stops its citation retry loop
	citationCreateDatabase(t, store, "vault")
	citationSaveMemory(t, ctx, store, "p1", "prime", 0, "", "prime target", "body")
	citationSaveMemory(t, ctx, store, "v1", "vault", 0, "", "vault target", "body")
	return ctx, store, dir
}

// citationEdgeRows lists source's stored citation rows as "db:id" targets,
// plus its manual (non-citation) rows, as the graph and crosslink queries see them.
func citationEdgeRows(t *testing.T, ctx context.Context, store *Store, database string, id int64) (citations, manual []string) {
	t.Helper()
	page, err := store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: database, MemoryID: id, Direction: "outgoing", Limit: 100})
	if err != nil && !strings.Contains(err.Error(), "does not exist") { // a deleted source has no graph page; its crosslinks still answer
		t.Fatalf("graph query %s:%d: %v", database, id, err)
	}
	for _, edge := range page.Edges {
		target := database + ":" + itoa(edge.Target.ID)
		if edge.Class == "citation" && edge.RelationType == "references" {
			citations = append(citations, target)
		} else {
			manual = append(manual, target)
		}
	}
	cross, err := NewCrosslinkService(store, store, nil).QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: database, MemoryID: id, Limit: 100})
	if err != nil {
		t.Fatalf("crosslink query %s:%d: %v", database, id, err)
	}
	for _, row := range cross.Rows {
		if row.Source.Database != database || row.Source.MemoryID != id {
			continue
		}
		target := row.Target.Database + ":" + itoa(row.Target.MemoryID)
		if row.ClassName == "citation" && row.RelationType == "references" {
			citations = append(citations, target)
		} else {
			manual = append(manual, target)
		}
	}
	return citations, manual
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func citationEdit(t *testing.T, ctx context.Context, store *Store, database string, id int64, search, replace string) seam.PalaceMemoryReceipt {
	t.Helper()
	receipt, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "edit-" + search, Database: database, Action: "edit",
		Memory: seam.PalaceMemory{ID: id}, Edits: []seam.PalaceMemoryEdit{{Search: search, Replace: &replace}}})
	if err != nil {
		t.Fatalf("edit %s:%d: %v", database, id, err)
	}
	return receipt
}

func TestCitationEdgesFollowSaveEditDeleteAndSpareManualRows(t *testing.T) {
	ctx, store, _ := citationEdgeStore(t, slog.Default())
	saved := citationSaveMemory(t, ctx, store, "src", "prime", 0, "", "cites prime:1", "also vault:1, dangling prime:999, self prime:2, url https://prime:7/x")
	got := saved.CitationEdges
	if got == nil || got.Added != 2 || got.Dangling != 1 || got.Outcome != seam.PalaceCitationEdgesApplied {
		t.Fatalf("save receipt citation_edges = %+v, want added 2, dangling 1, applied", got)
	}
	src := saved.Memory.ID
	strength := 0.5
	if _, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "manual-local", Database: "prime", Action: "link", SourceID: src, TargetID: 1, RelationType: string(RelationRelatesTo), Strength: &strength}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MutateCrosslink(ctx, seam.PalaceCrosslinkMutation{CommandID: "manual-cross", Action: "link", SourceDB: "prime", SourceID: src, TargetDB: "vault", TargetID: 1, RelationType: string(RelationRelatesTo), Strength: &strength}); err != nil {
		t.Fatal(err)
	}
	citations, manual := citationEdgeRows(t, ctx, store, "prime", src)
	if strings.Join(citations, ",") != "prime:1,vault:1" || len(manual) != 2 {
		t.Fatalf("after save: citations %v manual %v, want [prime:1 vault:1] and two manual rows", citations, manual)
	}

	edited := citationEdit(t, ctx, store, "prime", src, "also vault:1, ", "also ")
	if edited.CitationEdges == nil || edited.CitationEdges.Removed != 1 || edited.CitationEdges.Added != 0 {
		t.Fatalf("edit receipt = %+v, want removed 1", edited.CitationEdges)
	}
	citations, manual = citationEdgeRows(t, ctx, store, "prime", src)
	if strings.Join(citations, ",") != "prime:1" || len(manual) != 2 {
		t.Fatalf("after edit: citations %v manual %v, want [prime:1] and both manual rows kept", citations, manual)
	}

	// Reopen cold: the same-database row rode in the journal frame.
	reopened, err := Open(ctx, store.dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, reopened)
	if citations, _ = citationEdgeRows(t, ctx, reopened, "prime", src); strings.Join(citations, ",") != "prime:1" {
		t.Fatalf("after reopen: citations %v, want [prime:1]", citations)
	}

	// Archive drops the source's citation rows; unarchive puts them back.
	for _, archived := range []bool{true, false} {
		if _, err := reopened.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "arch", Database: "prime", Action: "save",
			Memory: seam.PalaceMemory{ID: src, MemoryType: "note", Subject: "cites prime:1", Content: "body", Archived: archived}}); err != nil {
			t.Fatal(err)
		}
		if citations, _ = citationEdgeRows(t, ctx, reopened, "prime", src); (len(citations) == 0) != archived {
			t.Fatalf("archived=%t: citations %v", archived, citations)
		}
	}

	// A cross citation INTO prime:1 goes with prime:1's delete, like the
	// same-database rows into it: a dangling citation keeps no edge.
	into := citationSaveMemory(t, ctx, reopened, "into", "vault", 0, "", "cites prime:1", "body")
	citationSaveMemory(t, ctx, reopened, "resave", "prime", src, "", "cites vault:1", "body")
	if _, err := reopened.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "del", Database: "prime", Action: "delete", Memory: seam.PalaceMemory{ID: src}}); err != nil {
		t.Fatal(err)
	}
	if citations, _ = citationEdgeRows(t, ctx, reopened, "prime", src); len(citations) != 0 {
		t.Fatalf("after delete: citations from the deleted source %v, want none", citations)
	}
	if citations, _ = citationEdgeRows(t, ctx, reopened, "vault", into.Memory.ID); strings.Join(citations, ",") != "prime:1" {
		t.Fatalf("before the target delete: %v, want [prime:1]", citations)
	}
	deleted, err := reopened.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "del1", Database: "prime", Action: "delete", Memory: seam.PalaceMemory{ID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if deleted.CitationEdges == nil || deleted.CitationEdges.Removed != 1 {
		t.Fatalf("target delete receipt = %+v, want the one crosslink into it removed", deleted.CitationEdges)
	}
	if citations, _ = citationEdgeRows(t, ctx, reopened, "vault", into.Memory.ID); len(citations) != 0 {
		t.Fatalf("edge into a deleted memory: %v, want none (quarry DropCrossCitationsFor)", citations)
	}
	drift, err := NewCitationsService(reopened, nil).QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "drift", Databases: []string{"prime", "vault"}})
	if err != nil {
		t.Fatal(err)
	}
	cross := drift.Drift[len(drift.Drift)-1]
	if len(cross.Extra) != 0 || len(cross.Missing) != 0 {
		t.Fatalf("cross drift after target delete = %+v, want no extra and no missing row", cross)
	}
}

func TestCitationEdgesPendingWhileTargetUnavailableThenLand(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	prior := citationRetryDelay
	citationRetryDelay = func(int) time.Duration { return time.Hour } // passes are driven by hand below
	t.Cleanup(func() { citationRetryDelay = prior })
	ctx, store, dir := citationEdgeStore(t, log)
	vault := filepath.Join(dir, "vault.gob")
	if err := os.Rename(vault, vault+".away"); err != nil {
		t.Fatal(err)
	}
	saved := citationSaveMemory(t, ctx, store, "src", "prime", 0, "", "cites vault:1 and prime:1", "body")
	got := saved.CitationEdges
	if got == nil || got.Outcome != seam.PalaceCitationEdgesPending || got.Cause != "target_database_unavailable" || got.OutOfScope != 1 || got.Added != 1 {
		t.Fatalf("save with vault unreadable: %+v, want pending target_database_unavailable, out_of_scope 1, the local edge added", got)
	}
	if !strings.Contains(logs.String(), "edge_write_outcome=pending") {
		t.Fatalf("no pending write receipt in log:\n%s", logs.String())
	}
	// The pending follow-up is durable: a cold reopen still has it.
	reopened, err := Open(ctx, dir, "prime", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, reopened)
	reopened.mu.Lock()
	pending := len(reopened.cite.pending)
	for i := 0; i < citationRetryWarnAttempts; i++ {
		reopened.retryPendingCitationsLocked()
	}
	reopened.mu.Unlock()
	if pending != 1 || strings.Count(logs.String(), "level=WARN msg=\"palace citation edges still pending") != 1 {
		t.Fatalf("pending after reopen = %d, want 1; want exactly one WARN after %d failed passes:\n%s", pending, citationRetryWarnAttempts, logs.String())
	}
	if err := os.Rename(vault+".away", vault); err != nil {
		t.Fatal(err)
	}
	reopened.mu.Lock()
	left := reopened.retryPendingCitationsLocked()
	reopened.mu.Unlock()
	citations, _ := citationEdgeRows(t, ctx, reopened, "prime", saved.Memory.ID)
	if left != 0 || strings.Join(citations, ",") != "prime:1,vault:1" {
		t.Fatalf("after vault returned: pending %d, citations %v, want 0 and [prime:1 vault:1]", left, citations)
	}
	if !strings.Contains(logs.String(), "palace citation edges recovered") || !strings.Contains(logs.String(), "operation=citation_edges_retry") {
		t.Fatalf("no recovery receipt in log:\n%s", logs.String())
	}
}
