// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_semantic call and
// asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Search sends the query
// text to the embedding endpoint before the catalog check, so the gate must
// be asked here. Class table: search read, embed write.
package palacesemantic

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describe(p request) (seam.PalaceAccessRequest, error) {
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action}
	switch p.Action {
	case "search":
		req.Class = seam.PalaceAccessClassRead
		req.Databases = []string{p.search().Database}
	case "embed":
		req.Class = seam.PalaceAccessClassWrite
		req.Databases = []string{p.embed().Database}
	default:
		return seam.PalaceAccessRequest{}, invalid("unknown Palace semantic action")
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
