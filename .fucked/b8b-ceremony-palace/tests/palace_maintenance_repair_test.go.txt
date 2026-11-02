package palace

// maintenance_repair_test.go — W-native, over the same fresh-temporary-store fixture
// as maintenance_audit_test.go. The quarry's repair path had no test at all, so
// nothing is "not carried"; and the quarry had only two of this command's four gates,
// so most of what is asserted here has no quarry counterpart by design.
//
// What it protects is the expensive failure: a repair that writes when a gate should
// have held, or that overwrites a Subject it is only allowed to fill. Every gate is
// asserted to return a PREVIEW naming itself rather than touching a byte.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (f *maintenanceFixture) repair(in seam.PalaceMaintenanceRepairRequest) seam.PalaceMaintenanceRepairReceipt {
	f.t.Helper()
	receipt, err := f.service.RepairPalace(f.ctx, in)
	if err != nil {
		f.t.Fatalf("RepairPalace(%+v): %v", in, err)
	}
	return receipt
}

// backupReceiptID takes a real backup through palace-backup.v1.md and returns the
// command id the repair gate will be given. A repair can never run without a
// recovery path, so the test has to build a real one.
func (f *maintenanceFixture) backupReceiptID() string {
	f.t.Helper()
	receipt, err := f.store.Backup(f.ctx, seam.PalaceBackupMutation{
		CommandID: f.nextCommandID(), Action: "backup", Databases: []string{"main"}})
	if err != nil {
		f.t.Fatalf("Backup: %v", err)
	}
	if !receipt.VerifyOK {
		f.t.Fatalf("backup receipt did not verify: %+v", receipt)
	}
	return receipt.CommandID
}

func maintenanceSubject(t *testing.T, f *maintenanceFixture, id int64) string {
	t.Helper()
	memory, err := f.store.Get(f.ctx, "main", id)
	if err != nil {
		t.Fatalf("Get(%d): %v", id, err)
	}
	return memory.Subject
}

// A dry run returns the frozen plan, its preview_digest and its Generation, and
// writes nothing.
func TestRepairPalaceDryRunPreviewsAndWritesNothing(t *testing.T) {
	f := newMaintenanceFixture(t)
	empty := f.memory("", "  the   first eighty runes of this body are what a mechanical subject may honestly say  ")

	receipt := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "repair-preview", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true})
	if receipt.Outcome != seam.PalaceMaintenanceOutcomePreview || receipt.Gate != maintenanceGateDryRun {
		t.Fatalf("outcome/gate = %q/%q, want preview held by dry_run", receipt.Outcome, receipt.Gate)
	}
	if receipt.PreviewDigest == "" || receipt.Generation.Digest == "" {
		t.Fatalf("preview lost its digest or Generation: %+v", receipt)
	}
	if receipt.Planned != 1 || receipt.WouldRepair != 1 || len(receipt.Targets) != 1 {
		t.Fatalf("plan = %+v, want one would_repair target", receipt)
	}
	target := receipt.Targets[0]
	if target.MemoryID != empty || target.Disposition != seam.PalaceMaintenanceDispositionWouldRepair {
		t.Fatalf("target = %+v, want would_repair for %d", target, empty)
	}
	if target.ProposedSubject == "" || target.ObservedUpdated == "" {
		t.Fatalf("target lost its proposed value or observed instant: %+v", target)
	}
	if !receipt.AddOnly {
		t.Fatal("the reply did not state ruling 14's add-only restriction")
	}
	if maintenanceSubject(t, f, empty) != "" {
		t.Fatal("a dry run wrote a subject")
	}
}

// Each of the four gates holds on its own and names itself, and none of them writes.
func TestRepairPalaceEveryGateHoldsAndNamesItself(t *testing.T) {
	f := newMaintenanceFixture(t)
	empty := f.memory("", "a body with no subject")
	preview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "repair-plan", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true})
	backup := f.backupReceiptID()

	cases := []struct {
		name     string
		request  seam.PalaceMaintenanceRepairRequest
		wantGate string
	}{
		{"dry_run still true", seam.PalaceMaintenanceRepairRequest{CommandID: "g1", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true, Confirm: true,
			PreviewDigest: preview.PreviewDigest, BackupReceiptID: backup}, maintenanceGateDryRun},
		{"confirm not true", seam.PalaceMaintenanceRepairRequest{CommandID: "g2", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false,
			PreviewDigest: preview.PreviewDigest, BackupReceiptID: backup}, maintenanceGateConfirm},
		{"no preview digest", seam.PalaceMaintenanceRepairRequest{CommandID: "g3", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
			BackupReceiptID: backup}, maintenanceGatePreviewDigest},
		{"wrong preview digest", seam.PalaceMaintenanceRepairRequest{CommandID: "g4", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
			PreviewDigest: "0000", BackupReceiptID: backup}, maintenanceGatePreviewDigest},
		{"no backup receipt", seam.PalaceMaintenanceRepairRequest{CommandID: "g5", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
			PreviewDigest: preview.PreviewDigest}, maintenanceGateBackupReceipt},
		{"unknown backup receipt", seam.PalaceMaintenanceRepairRequest{CommandID: "g6", Database: "main",
			Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
			PreviewDigest: preview.PreviewDigest, BackupReceiptID: "never-taken"}, maintenanceGateBackupReceipt},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			receipt := f.repair(testCase.request)
			if receipt.Outcome != seam.PalaceMaintenanceOutcomePreview {
				t.Fatalf("outcome = %q, want a preview", receipt.Outcome)
			}
			if receipt.Gate != testCase.wantGate {
				t.Fatalf("gate = %q, want %q", receipt.Gate, testCase.wantGate)
			}
			if maintenanceSubject(t, f, empty) != "" {
				t.Fatalf("gate %q let a write through", testCase.wantGate)
			}
		})
	}
}
