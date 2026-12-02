package palace

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

// A legacy Palace snapshot has citation text but no derived edge rows. Write
// it directly once per database so the test neither backfills as it seeds nor
// pays the cost of thousands of unrelated fsyncs.
func seedLegacyCitationSummary(t *testing.T, store *Store, database string, count int, subject func(int) string) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	engine, err := store.readExistingEngineLocked(database)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 1; i <= count; i++ {
		id := int64(i)
		engine.Memories[id] = &Memory{ID: id, Subject: subject(i), CreatedAt: now, UpdatedAt: now}
	}
	engine.NextID = int64(count + 1)
	if err := store.saveSnapshotLocked(database); err != nil {
		t.Fatal(err)
	}
}

func citationSummaryFixture(t *testing.T) (context.Context, *Store, []string) {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	store, err := Open(ctx, t.TempDir(), "prime", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	names := []string{"prime"}
	for i := 1; i < 23; i++ {
		name := fmt.Sprintf("db%02d", i)
		citationCreateDatabase(t, store, name)
		names = append(names, name)
	}
	return ctx, store, names
}

func runCitationSummaryTool(t *testing.T, ctx context.Context, service seam.PalaceCitationsService, names []string, action string) tools.ToolResult {
	t.Helper()
	args, err := json.Marshal(struct {
		Action    string   `json:"action"`
		Databases []string `json:"databases"`
	}{action, names})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := palacecitations.Handler(service)(ctx, tools.ToolCall{Name: palacecitations.FamilyName, Arguments: args})
	if err != nil || reply.IsError {
		t.Fatalf("%s over %d databases: %v, %s", action, len(names), err, reply.Content)
	}
	return reply
}

func TestCitationStatsStreamsBeyondProjectionRetention(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	const sources, targets = 1301, 64
	subject := citationSummaryReferences("db01", targets)
	seedLegacyCitationSummary(t, store, "db01", targets, func(int) string { return "target" })
	seedLegacyCitationSummary(t, store, "prime", sources, func(int) string { return subject })
	service := NewCitationsService(store, nil)
	reply := runCitationSummaryTool(t, ctx, service, names, "stats")
	var got struct {
		Citations seam.PalaceCitationsReply `json:"citations"`
	}
	if err := json.Unmarshal([]byte(reply.Content), &got); err != nil {
		t.Fatal(err)
	}
	want := seam.PalaceCitationsStats{Sources: sources, Targets: targets, Postings: sources * targets, CrossDB: sources * targets, Quarantined: "not-observed"}
	if got.Citations.Stats == nil || *got.Citations.Stats != want || len(got.Citations.Generations) != len(names) {
		t.Fatalf("stats = %+v; want %+v and %d generations", got.Citations, want, len(names))
	}
}

func TestCitationStatsAndRepairDryRunFullScopeSummary(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	const sources, postings, dangling = 1301, 4720, 6
	// Every database contributes citing memories. The first 817 sources
	// have four targets; the other 484 have three. The first six
	// databases each have one source that also cites a missing ID.
	type databaseCounts struct{ sources, postings, dangling int }
	expected := make(map[string]databaseCounts, len(names))
	sourceOffset, targets := 0, 0
	for i, database := range names {
		count := sources / len(names)
		if i < sources%len(names) {
			count++
		}
		row := databaseCounts{sources: count}
		seedLegacyCitationSummary(t, store, database, count+4, func(id int) string {
			if id <= 4 {
				return "target"
			}
			n := 3
			if sourceOffset+id-4 <= postings-3*sources {
				n = 4
			}
			row.postings += n
			text := citationSummaryReferences(database, n)
			if i < dangling && id == 5 {
				text += " " + database + ":9999"
				row.dangling++
			}
			return text
		})
		expected[database] = row
		targets += 3 + row.dangling
		if row.postings > 3*count {
			targets++
		}
		sourceOffset += count
	}
	service := NewCitationsService(store, nil)
	result := runCitationSummaryTool(t, ctx, service, names, "stats")
	var stats struct {
		Citations seam.PalaceCitationsReply `json:"citations"`
	}
	if err := json.Unmarshal([]byte(result.Content), &stats); err != nil {
		t.Fatal(err)
	}
	want := seam.PalaceCitationsStats{Sources: sources, Targets: targets, Postings: postings + dangling, Dangling: dangling, Quarantined: "not-observed"}
	if stats.Citations.Stats == nil || *stats.Citations.Stats != want || len(stats.Citations.Generations) != len(names) {
		t.Fatalf("stats = %+v; want %+v and %d generations", stats.Citations, want, len(names))
	}
	before, err := store.CurrentGeneration(ctx, "prime")
	if err != nil {
		t.Fatal(err)
	}
	statsBytes := len(result.Content)
	result = runCitationSummaryTool(t, ctx, service, names, "repair")
	var repair struct {
		Repair seam.PalaceCitationsRepairReceipt `json:"repair"`
	}
	if err := json.Unmarshal([]byte(result.Content), &repair); err != nil {
		t.Fatal(err)
	}
	got := repair.Repair
	if got.Applied || !got.DryRun || got.Created != postings || got.Removed != 0 || got.Dangling != dangling || len(got.Databases) != len(names) {
		t.Fatalf("repair = %+v; want dry run, %d creates and %d dangling across %d databases", got, postings, dangling, len(names))
	}
	t.Logf("23 database tool result: stats %d bytes, repair dry run %d bytes", statsBytes, len(result.Content))
	for _, row := range got.Databases {
		want, ok := expected[row.Database]
		if !ok || row.Unavailable || row.Sources != want.sources || row.Created != want.postings || row.Dangling != want.dangling {
			t.Fatalf("unexpected database summary: %+v", row)
		}
	}
	after, err := store.CurrentGeneration(ctx, "prime")
	if err != nil || after != before {
		t.Fatalf("dry-run changed the database generation from %+v to %+v: %v", before, after, err)
	}
}

func citationSummaryReferences(name string, count int) string {
	var b strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, " %s:%d", name, i)
	}
	return b.String()
}
