package palace

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// repair_subjects fills an empty Subject at once with no gates and leaves an
// authored Subject alone.
func TestRepairSubjectsFillsEmptyAndKeepsAuthored(t *testing.T) {
	f := newMaintenanceFixture(t)
	empty := f.memory("", "the body whose first words become the machine-derived subject")
	authored := f.memory("authored by a person", "body")

	receipt, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Outcome != seam.PalaceMaintenanceOutcomeApplied || receipt.Repaired != 1 || receipt.SavedAt == "" {
		t.Fatalf("receipt = %+v, want one repaired and applied", receipt)
	}
	if got, err := f.store.Get(f.ctx, "main", empty); err != nil || got.Subject == "" || got.SourceContext == "" {
		t.Fatalf("empty memory not filled: %+v, %v", got, err)
	}
	if got, err := f.store.Get(f.ctx, "main", authored); err != nil || got.Subject != "authored by a person" {
		t.Fatalf("authored subject changed: %+v, %v", got, err)
	}
}

// prune_edges only reports.
func TestPruneEdgesReportsAndWritesNothing(t *testing.T) {
	f := newMaintenanceFixture(t)
	receipt, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		Database: "main", Action: seam.PalaceMaintenanceActionPruneEdges})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Outcome != seam.PalaceMaintenanceOutcomeReport || receipt.Repaired != 0 {
		t.Fatalf("receipt = %+v, want a report", receipt)
	}
}
