// W-native; no quarry provenance.
//
// access.go builds the access request for each decoded palace_graph action
// and asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Each describer takes the
// same decoded struct its action executes, so the database the gate sees is
// the database the service acts on. Class table: query/context/expand read,
// link/unlink write.
package palacegraph

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describeQuery(p request) (seam.PalaceAccessRequest, error) {
	if p.Action != "query" {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace graph action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead, Databases: []string{p.query().Database}}, nil
}

func describeContext(p contextRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != "context" {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace graph action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead, Databases: []string{p.query().Database}}, nil
}

func describeExpand(p expandRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != "expand" {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace graph action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead, Databases: []string{p.query().Database}}, nil
}

func describeMutation(p mutationRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != "link" && p.Action != "unlink" {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace graph action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassWrite, Databases: []string{p.mutation().Database}}, nil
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
