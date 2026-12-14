package palace

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type citationVisibilityRegressionGate struct {
	access seam.PalaceFaceAccess
}

func (g citationVisibilityRegressionGate) Authorize(context.Context, seam.PalaceAccessRequest) error {
	return nil
}

func (g citationVisibilityRegressionGate) Visible(database string) bool {
	return g.access.Level(database) != seam.PalaceAccessNone
}

// A face's vocabulary changes citation recognition even when its source
// database scope is identical to an in-app query's scope.
func TestCitationProjectionUsesVisibleVocabularyAcrossSameScope(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	citationCreateDatabase(t, store, "hiddenDB")
	citationSaveMemory(t, ctx, store, "source", "prime", 0, "", "visible source", "This cites hiddenDB:7.")
	service := NewCitationsService(store, slog.Default())
	scope := []string{"prime"}
	query := seam.PalaceCitationsQuery{Action: "stats", Databases: scope}

	read := func(ctx context.Context, wantPostings, wantOutOfScope int) {
		t.Helper()
		reply, err := service.QueryCitations(ctx, query)
		if err != nil {
			t.Fatalf("citation stats: %v", err)
		}
		if reply.Stats == nil || reply.Stats.Postings != wantPostings || reply.Stats.OutOfScope != wantOutOfScope {
			t.Fatalf("citation stats = %+v, want postings=%d out_of_scope=%d", reply.Stats, wantPostings, wantOutOfScope)
		}
	}

	read(ctx, 1, 1)
	restricted := seam.WithPalaceGate(ctx, citationVisibilityRegressionGate{access: seam.PalaceFaceAccess{
		Default:   seam.PalaceAccessRead,
		Databases: map[string]seam.PalaceAccessLevel{"hiddenDB": seam.PalaceAccessNone},
	}})
	read(restricted, 0, 0)
	read(ctx, 1, 1)
}
