// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_index call and
// asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Class table:
// status/coverage read, start/stop/resume write.
package palaceindex

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describe(p request) (seam.PalaceAccessRequest, error) {
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action}
	switch p.Action {
	case "status":
		req.Class = seam.PalaceAccessClassRead
		req.Databases = []string{p.query().Database}
	case "coverage":
		// The coverage reader trims its database name (internal/palace/
		// index_coverage.go), so coverage() hands it the trimmed value and the
		// request reports that same value.
		req.Class = seam.PalaceAccessClassRead
		req.Databases = []string{p.coverage().Database}
	case "start":
		req.Class = seam.PalaceAccessClassWrite
		req.Databases = []string{p.start().Database}
	case "stop", "resume":
		req.Class = seam.PalaceAccessClassWrite
		req.Databases = []string{p.control().Database}
	default:
		return seam.PalaceAccessRequest{}, invalid("unknown Palace index action")
	}
	return req, nil
}

// authorize asks the gate (if any) about the decoded call. A refusal is
// returned exactly as the gate worded it.
func authorize(ctx context.Context, p request) error {
	req, err := describe(p)
	if err != nil {
		return err
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases)
	if err := seam.AuthorizePalace(ctx, req); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases, "error", err)
		return err
	}
	return nil
}
