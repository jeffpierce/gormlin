package palace

// maintenance_repair.go — the Palace repair command. repair_subjects fills an
// EMPTY Subject with a mechanical derivation of how the memory starts and appends a
// timestamped marker to SourceContext; it never overwrites a non-empty Subject and
// never invents a summary (this path has no model access). The audit is the
// read-only look beforehand, so repair does the fill directly. prune_edges only
// reports dangling rows: repairing one without knowing how it appeared masks a
// defect instead of curing it. maintenance_repair_apply.go holds the one atomic
// write.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maintenanceAutoSubjectPrefix tags a derived subject as machine-derived rather
	// than authored; the derived text is the content's first ~80 runes backed off to
	// a word boundary.
	maintenanceAutoSubjectPrefix = "[auto-subject] "
	maintenanceAutoSubjectRunes  = 80
)

// RepairPalace is gormlin.palace.maintenance.repair.v1.
func (m *MaintenanceService) RepairPalace(ctx context.Context, in seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	if m == nil || m.store == nil || m.source == nil {
		return seam.PalaceMaintenanceRepairReceipt{}, projectionUnavailable(
			"The Palace maintenance service is unavailable.", CauseProjectionUnavailable)
	}
	if err := maintenanceValidRepair(in); err != nil {
		return seam.PalaceMaintenanceRepairReceipt{}, err
	}
	writer := m.store.writerStamp(ctx, "RepairPalace")

	view, err := m.source.AcquireView(ctx, in.Database)
	if err != nil {
		return seam.PalaceMaintenanceRepairReceipt{}, err
	}
	plan, err := m.repairPlan(ctx, view, in)
	generation := view.Generation()
	view.Release()
	if err != nil {
		return seam.PalaceMaintenanceRepairReceipt{}, err
	}
	if in.Action == seam.PalaceMaintenanceActionPruneEdges {
		receipt := plan.receipt(in)
		receipt.Outcome = seam.PalaceMaintenanceOutcomeReport
		m.log.Info("palace maintenance prune_edges report", "module", "palace", "op", "maintenance_repair",
			"db", in.Database, "gen_seq", generation.Sequence, "dangling", len(plan.dangling), "outcome", "report")
		return receipt, nil
	}
	return m.repairApply(ctx, in, plan, generation, writer)
}
