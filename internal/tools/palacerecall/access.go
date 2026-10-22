// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_recall action and
// asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Recall sends the query
// text to the embedding endpoint before the catalog check, so the gate must be
// asked here. Class table: single and many are reads on EVERY named database.
package palacerecall

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describeSingle(p singleRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionSingle {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace recall action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead,
		Databases: []string{p.request().Database}}, nil
}

func describeMany(p manyRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionMany {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace recall action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead,
		Databases: append([]string(nil), p.request().Databases...)}, nil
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
