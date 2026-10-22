package palace

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type crosslinkVisibilityTestGate struct {
	access seam.PalaceFaceAccess
}

func (g crosslinkVisibilityTestGate) Authorize(context.Context, seam.PalaceAccessRequest) error {
	return nil
}

func (g crosslinkVisibilityTestGate) Visible(database string) bool {
	return g.access.Level(database) != seam.PalaceAccessNone
}

// TestCrosslinkReadsFilterHiddenRowsBeforePaging keeps the witnessed failure
// from returning a hidden-first row or counting it in a reader's total, while
// proving the same service still serves the full immutable row set to in-app
// calls without a face gate.
func TestCrosslinkReadsFilterHiddenRowsBeforePaging(t *testing.T) {
	ctx, _, service := crosslinkReadFixture(t) // attic sorts before visible vault
	reader := seam.WithPalaceGate(ctx, crosslinkVisibilityTestGate{access: seam.PalaceFaceAccess{
		Default:   seam.PalaceAccessRead,
		Databases: map[string]seam.PalaceAccessLevel{"attic": seam.PalaceAccessNone},
	}})
	query := seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Limit: 1}
	follow := seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: []string{"prime", "vault"}, Limit: 1}

	for _, test := range []struct {
		name string
		read func(context.Context) (string, int, error)
	}{
		{name: "query", read: func(ctx context.Context) (string, int, error) {
			page, err := service.QueryCrosslinks(ctx, query)
			if err != nil || len(page.Rows) == 0 {
				return "", page.Total, err
			}
			return page.Rows[0].Target.Database, page.Total, nil
		}},
		{name: "follow", read: func(ctx context.Context) (string, int, error) {
			page, err := service.FollowCrosslinks(ctx, follow)
			if err != nil || len(page.Rows) == 0 {
				return "", page.Total, err
			}
			return page.Rows[0].Target.Database, page.Total, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, total, err := test.read(ctx)
			if err != nil || first != "attic" || total != 2 {
				t.Fatalf("ungated first=%q total=%d err=%v, want attic/2", first, total, err)
			}
			first, total, err = test.read(reader)
			if err != nil || first != "vault" || total != 1 {
				t.Fatalf("reader first=%q total=%d err=%v, want vault/1", first, total, err)
			}
			first, total, err = test.read(ctx)
			if err != nil || first != "attic" || total != 2 {
				t.Fatalf("ungated reread first=%q total=%d err=%v, want attic/2", first, total, err)
			}
		})
	}
}
