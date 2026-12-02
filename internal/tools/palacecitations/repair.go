package palacecitations

// repair.go - action repair: the citation edge backfill. Unlike the four
// reads it is a command, owned by the Palace store
// (seam.PalaceCitationsRepairService); dry_run defaults to true and writes
// nothing, and applying needs dry_run false plus confirm true, which the store
// enforces. Same strict-decode rule as request.go.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const actionRepair = "repair"

type repairRequest struct {
	Action    string   `json:"action"`
	Databases []string `json:"databases"`
	DryRun    *bool    `json:"dry_run"`
	Confirm   bool     `json:"confirm"`
}

type repairResult struct {
	Repair seam.PalaceCitationsRepairReceipt `json:"repair"`
}

func handleRepair(ctx context.Context, raw []byte, service seam.PalaceCitationsService) (tools.ToolResult, error) {
	var p repairRequest
	if err := strictDecode(raw, &p, actionRepair, "repair takes action, databases, dry_run and confirm only"); err != nil {
		return tools.ToolResult{}, err
	}
	if p.Action != actionRepair {
		return tools.ToolResult{}, invalid("action must be " + actionRepair)
	}
	req := seam.PalaceCitationsRepairRequest{Databases: copyNames(p.Databases), DryRun: p.DryRun == nil || *p.DryRun, Confirm: p.Confirm}
	class := seam.PalaceAccessClassRead
	if !req.DryRun {
		class = seam.PalaceAccessClassWrite
	}
	if err := seam.AuthorizePalace(ctx, seam.PalaceAccessRequest{Family: FamilyName, Action: actionRepair, Class: class, Databases: unique(req.Databases)}); err != nil {
		return tools.ToolResult{}, err
	}
	repairer, ok := service.(seam.PalaceCitationsRepairService)
	if service == nil || !ok {
		return tools.ToolResult{}, unavailable("Palace citation repair is unavailable on this host")
	}
	receipt, err := repairer.RepairCitations(ctx, req)
	if err != nil {
		return tools.ToolResult{}, serviceError(err)
	}
	return boundedJSON(repairResult{Repair: receipt})
}
