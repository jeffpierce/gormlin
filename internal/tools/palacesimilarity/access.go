// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_similarity action
// and asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Class table: neighbors and
// stats are reads on the one named database.
package palacesimilarity

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describeNeighbors(p neighborsRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionNeighbors {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace similarity action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead,
		Databases: []string{p.request().Database}}, nil
}

func describeStats(p statsRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionStats {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace similarity action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead,
		Databases: []string{p.request().Database}}, nil
}

// authorize asks the gate (if any) about one described action. A refusal is
// returned exactly as the gate worded it.
func authorize(ctx context.Context, req seam.PalaceAccessRequest, describeErr error) error {
	if describeErr != nil {
		return describeErr
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases)
	if err := seam.AuthorizePalace(ctx, req); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases, "error", err)
		return err
	}
	return nil
}
