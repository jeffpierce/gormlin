package palace

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// bugs gormlin_bugs:539 — a repeat link of the same (source, target,
// relation_type, class) must not store a second identical edge.
func TestGraphLinkRepeatIsIdempotent(t *testing.T) {
	var buf bytes.Buffer
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewJSONHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	f := &graphContextFixture{t: t, ctx: ctx, store: store}
	a, b := f.memory("a"), f.memory("b")
	link := func(id string, bidirectional bool) seam.PalaceGraphReceipt {
		t.Helper()
		strength := 1.0
		r, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: id, Database: "main", Action: "link", SourceID: a, TargetID: b, RelationType: "supersedes", Strength: &strength, Bidirectional: bidirectional})
		if err != nil {
			t.Fatalf("link %s: %v", id, err)
		}
		return r
	}
	count := func() int {
		t.Helper()
		page, err := store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "main", MemoryID: a, Direction: "both", Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return page.Total
	}
	first := link("first", false)
	if first.Added != 1 || first.AlreadyPresent {
		t.Fatalf("first link = %+v, want added 1, not already_present", first)
	}
	again := link("second-new-command-id", false)
	if again.Added != 0 || !again.AlreadyPresent || again.GraphRevision != first.GraphRevision {
		t.Fatalf("repeat link = %+v, want added 0, already_present, revision %d", again, first.GraphRevision)
	}
	if n := count(); n != 1 {
		t.Fatalf("edges after repeat link = %d, want 1", n)
	}
	if !strings.Contains(buf.String(), `"cause":"graph_edge_already_present"`) {
		t.Fatalf("repeat link left no already_present log line: %s", buf.String())
	}
	// Bidirectional over an existing forward edge adds only the missing reverse row.
	both := link("both", true)
	if both.Added != 1 || both.AlreadyPresent {
		t.Fatalf("bidirectional over existing forward = %+v, want added 1", both)
	}
	if again := link("both-again", true); again.Added != 0 || !again.AlreadyPresent {
		t.Fatalf("repeat bidirectional = %+v, want already_present", again)
	}
	if n := count(); n != 2 {
		t.Fatalf("edges after bidirectional = %d, want 2", n)
	}
	removed, err := store.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "unlink", Database: "main", Action: "unlink", SourceID: a, TargetID: b, RelationType: "supersedes"})
	if err != nil || removed.Removed != 1 {
		t.Fatalf("unlink = %+v, %v; want removed 1", removed, err)
	}
}
