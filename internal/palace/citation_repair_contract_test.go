package palace

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCitationRepairOrderAndResolution(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	citationCreateDatabase(t, store, "vault")
	citationSaveMemory(t, ctx, store, "target", "prime", 0, "", "target", "body")
	source := citationSaveMemory(t, ctx, store, "source", "prime", 0, "", "prime:999 prime:1 vault:5", "prime:1")
	service := NewCitationsService(store, slog.Default())
	query := seam.PalaceCitationsQuery{Action: "forward", Databases: []string{"prime"}, Database: "prime", MemoryID: source.Memory.ID, Limit: 1}
	first, err := service.QueryCitations(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Forward) != 1 || first.Forward[0].Target.ID != 999 || first.Forward[0].Resolution != "dangling" {
		t.Fatalf("first page: %+v", first.Forward)
	}
	query.Limit = 10
	all, err := service.QueryCitations(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Forward) != 3 || all.Forward[0].Resolution != "dangling" || all.Forward[1].Resolution != "resolved" || all.Forward[2].Resolution != "out_of_scope" || all.Forward[2].Resolved {
		t.Fatalf("ordered classifications: %+v", all.Forward)
	}
	stripCitationEdges(t, store) // drift on a Palace written before writes kept citation edges
	drift, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "drift", Databases: []string{"prime"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(drift.Drift) == 0 || len(drift.Drift[0].Missing) != 1 || !drift.Drift[0].Missing[0].Resolved || drift.Drift[0].Missing[0].Resolution != "resolved" {
		t.Fatalf("missing stored edge must retain target existence: %+v", drift.Drift)
	}
}

func TestCitationCatalogBoundAndRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	citationCreateDatabase(t, store, "zeta")
	citationCreateDatabase(t, store, "alpha")
	count, bytes, err := store.CitationCatalogFootprint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CitationCatalogNamesBounded(ctx, count, bytes-1); err == nil || errorCause(err) != CauseProjectionBoundExceeded {
		t.Fatalf("bound refusal: %v", err)
	}
	names, err := store.CitationCatalogNamesBounded(ctx, count, bytes)
	if err != nil || !reflect.DeepEqual(names, []string{"alpha", "prime", "zeta"}) {
		t.Fatalf("sorted bounded catalog: %v, %v", names, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := store.CitationCatalogFootprint(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled measure: %v", err)
	}
	service := NewCitationsService(store, slog.Default())
	if _, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: []string{"prime"}}); err != nil {
		t.Fatalf("read after refusal: %v", err)
	}
}

func TestCitationBacklinkPagesRemainUniqueAtHighFanIn(t *testing.T) {
	ctx, store, databases := citationSummaryFixture(t)
	const count = 1024
	seedLegacyCitationSummary(t, store, "prime", count+1, func(id int) string {
		if id == 1 {
			return "target"
		}
		return "prime:1 prime:1"
	})
	service := NewCitationsService(store, nil)
	query := seam.PalaceCitationsQuery{Action: "backlinks", Databases: databases[:1], Database: "prime", MemoryID: 1, Limit: 100}
	seen := 0
	for {
		page, err := service.QueryCitations(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if page.VisibleTotal != count || len(page.Backlinks) == 0 {
			t.Fatalf("backlinks total=%d, page size=%d; want %d unique sources and a nonempty page", page.VisibleTotal, len(page.Backlinks), count)
		}
		for _, row := range page.Backlinks {
			if row.Source.Database != "prime" || row.Source.ID != int64(seen+2) {
				t.Fatalf("backlink %d: %+v", seen, row)
			}
			seen++
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == query.Cursor || seen >= count {
			t.Fatal("unexpected backlink continuation")
		}
		query.Cursor = page.NextCursor
	}
	if seen != count {
		t.Fatalf("read %d backlinks, want %d", seen, count)
	}
}

type unsupportedCitationCatalogSource struct{ ProjectionSource }

func (s unsupportedCitationCatalogSource) CitationCatalogFootprint(context.Context) (int, int, error) {
	return 1, 56, nil
}
func (s unsupportedCitationCatalogSource) CitationCatalogNamesBounded(context.Context, int, int) ([]string, error) {
	return []string{"bad:name"}, nil
}

func TestCitationUnsupportedCatalogNameRefuses(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	service := NewCitationsService(unsupportedCitationCatalogSource{store}, slog.Default())
	_, err = service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: []string{"prime"}})
	if err == nil || errorCause(err) != CauseProjectionUnavailable {
		t.Fatalf("unsupported catalog name: %v", err)
	}
}
