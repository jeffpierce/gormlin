// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_maintenance action
// and asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Class table: audit is a
// read. A repair is a read (a preview, which "writes nothing and leaves no
// artifact", internal/palace/maintenance_repair.go) unless the call would
// apply: dry_run false AND confirm true, which is the necessary condition for
// the service to reach its apply path. The describer is deliberately
// conservative about the rest: a call with both apply gates open asks for write
// even if a later gate (digest, backup receipt, prune_edges report-only) would
// hold it as a preview.
package palacemaintenance

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describeAudit(p auditRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionAudit {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace maintenance action")
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead,
		Databases: []string{p.query().Database}}, nil
}

func describeRepair(p repairRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionRepair || p.DryRun == nil || p.Confirm == nil {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace maintenance action")
	}
	in := p.request()
	class := seam.PalaceAccessClassRead
	if !in.DryRun && in.Confirm {
		class = seam.PalaceAccessClassWrite
	}
	return seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: class,
		Databases: []string{in.Database}}, nil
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
