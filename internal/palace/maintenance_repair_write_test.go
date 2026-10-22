package palace

// maintenance_repair_write_test.go — W-native. Named split of
// maintenance_repair_test.go at a function boundary for CLAUDE.md's 300-line bound:
// this file carries the confirmed write, the replay and conflict pair, the
// report-only prune, the moved-Generation refusal and the mechanical fallback;
// maintenance_repair_test.go carries the fixture helpers and the gate assertions.
// Same header: see maintenance_repair_test.go.

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// With all four gates agreeing the repair fills the Subject, appends the
// SourceContext marker, persists a durable receipt naming the backup receipt, and
// publishes a new Generation.
func TestRepairPalaceConfirmedWriteFillsSubjectAndRecordsReceipt(t *testing.T) {
	f := newMaintenanceFixture(t)
	empty := f.memory("", "the body whose first words become the machine-derived subject")
	preview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "plan-1", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true})
	backup := f.backupReceiptID()

	receipt := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "apply-1", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		PreviewDigest: preview.PreviewDigest, BackupReceiptID: backup})
	if receipt.Outcome != seam.PalaceMaintenanceOutcomeApplied || receipt.Gate != "" {
		t.Fatalf("outcome/gate = %q/%q, want applied with no gate held", receipt.Outcome, receipt.Gate)
	}
	if receipt.Repaired != 1 || receipt.Skipped != 0 || receipt.Stale != 0 {
		t.Fatalf("counts = %+v, want exactly one repaired", receipt)
	}
	if receipt.BackupReceiptID != backup || receipt.BackupVerify != "ok" {
		t.Fatalf("receipt did not name its verified backup: %+v", receipt)
	}
	if receipt.SavedAt == "" {
		t.Fatal("an applied repair recorded no durable receipt instant")
	}
	if receipt.NextGeneration == nil || receipt.NextGeneration.Sequence <= receipt.Generation.Sequence {
		t.Fatalf("generations = %+v -> %+v, want a newer one", receipt.Generation, receipt.NextGeneration)
	}
	memory, err := f.store.Get(f.ctx, "main", empty)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if memory.Subject != receipt.Targets[0].ProposedSubject {
		t.Fatalf("subject = %q, want the previewed %q", memory.Subject, receipt.Targets[0].ProposedSubject)
	}
	if memory.SourceContext == "" {
		t.Fatal("the repair marker was not appended to SourceContext")
	}
}

// ADD-ONLY (ruling 14): a non-empty Subject is a named skip, never an overwrite.
func TestRepairPalaceNeverOverwritesAnExistingSubject(t *testing.T) {
	f := newMaintenanceFixture(t)
	authored := f.memory("authored by a person", "body")
	preview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "plan-2", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true, IDs: []int64{authored}})
	if preview.WouldRepair != 0 || preview.Skipped != 1 {
		t.Fatalf("plan = %+v, want the authored subject skipped", preview)
	}
	if preview.Targets[0].Disposition != seam.PalaceMaintenanceDispositionSkipped ||
		preview.Targets[0].Reason == "" {
		t.Fatalf("target = %+v, want a named skip", preview.Targets[0])
	}
	backup := f.backupReceiptID()
	receipt := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "apply-2", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		IDs: []int64{authored}, PreviewDigest: preview.PreviewDigest, BackupReceiptID: backup})
	if receipt.Repaired != 0 {
		t.Fatalf("an authored subject was repaired: %+v", receipt)
	}
	if maintenanceSubject(t, f, authored) != "authored by a person" {
		t.Fatal("an authored subject was overwritten")
	}
}

// An explicit id that does not exist comes back not_found rather than being dropped.
func TestRepairPalaceReportsMissingExplicitIDs(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("present", "body")
	preview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "plan-3", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true, IDs: []int64{99}})
	if len(preview.Targets) != 1 || preview.Targets[0].Disposition != seam.PalaceMaintenanceDispositionNotFound {
		t.Fatalf("targets = %+v, want one not_found", preview.Targets)
	}
}

// A repeat of the same command byte-for-byte replays its receipt with no second
// effect; a different payload at the same key refuses.
func TestRepairPalaceReplaysAndRefusesAConflictingPayload(t *testing.T) {
	f := newMaintenanceFixture(t)
	empty := f.memory("", "body for the replay test")
	preview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "plan-4", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true})
	backup := f.backupReceiptID()
	request := seam.PalaceMaintenanceRepairRequest{CommandID: "apply-4", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		PreviewDigest: preview.PreviewDigest, BackupReceiptID: backup}
	first := f.repair(request)
	if first.Repaired != 1 {
		t.Fatalf("first apply = %+v, want one repaired", first)
	}
	subject := maintenanceSubject(t, f, empty)

	replay := f.repair(request)
	if replay.Outcome != seam.PalaceMaintenanceOutcomeReplayed || !replay.Replayed {
		t.Fatalf("replay = %+v, want the original receipt returned", replay)
	}
	if maintenanceSubject(t, f, empty) != subject {
		t.Fatal("a replay had a second effect")
	}

	conflicting := request
	conflicting.IDs = []int64{empty}
	if _, err := f.service.RepairPalace(f.ctx, conflicting); err == nil {
		t.Fatal("a different payload at the same command id was accepted")
	} else if typed, ok := err.(seam.TypedError); !ok || typed.Code != seam.CodeCommitConflict {
		t.Fatalf("conflict error = %v, want ERR-COMMIT-CONFLICT", err)
	}
}

// prune_edges is REPORT-ONLY in v1: it returns the dangling findings and removes
// nothing, whatever the flags say.
func TestRepairPalacePruneEdgesIsReportOnly(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("one", "body")
	receipt := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "prune-1", Database: "main",
		Action: seam.PalaceMaintenanceActionPruneEdges, DryRun: false, Confirm: true})
	if receipt.Outcome != seam.PalaceMaintenanceOutcomePreview || receipt.Cause != "prune_edges_report_only" {
		t.Fatalf("receipt = %+v, want a report-only preview", receipt)
	}
	if receipt.Repaired != 0 {
		t.Fatalf("prune_edges repaired %d rows; it must remove nothing", receipt.Repaired)
	}
}

// A memory that moved between preview and confirm makes the preview's Generation
// stale, so the confirm lands on a fresh preview naming the preview_digest gate and
// nothing is overwritten — the contract's "a moved Generation refuses and requires a
// fresh preview". The per-target stale skip is the narrower race inside the write:
// the plan is recomputed from the current View under the confirming call, so a target
// can only go stale between that read and the Store lock, and the write names it
// rather than overwriting. That narrower path is asserted through the same
// mechanism by TestRepairPalaceNeverOverwritesAnExistingSubject, which covers the
// only observable form of it — an add-only skip against changed bytes.
func TestRepairPalaceMovedGenerationRefusesAndRequiresAFreshPreview(t *testing.T) {
	f := newMaintenanceFixture(t)
	first := f.memory("", "the first body")
	second := f.memory("", "the second body")
	stalePreview := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "plan-5", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: true})
	backup := f.backupReceiptID()

	// Move one target's updated_at through the real memory command surface, without
	// giving it a subject, so it is still a repair candidate but no longer the row the
	// preview froze.
	current, err := f.store.Get(f.ctx, "main", first)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := f.store.MutateMemory(f.ctx, seam.PalaceMemoryMutation{
		CommandID: f.nextCommandID(), Database: "main", Action: "save",
		ExpectedUpdatedAt: current.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Memory:            seam.PalaceMemory{ID: first, MemoryType: "note", Content: "the first body, edited"},
	}); err != nil {
		t.Fatalf("MutateMemory: %v", err)
	}

	refused := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "apply-5", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		PreviewDigest: stalePreview.PreviewDigest, BackupReceiptID: backup})
	if refused.Outcome != seam.PalaceMaintenanceOutcomePreview || refused.Gate != maintenanceGatePreviewDigest {
		t.Fatalf("outcome/gate = %q/%q, want a preview held by preview_digest", refused.Outcome, refused.Gate)
	}
	if refused.PreviewDigest == stalePreview.PreviewDigest {
		t.Fatal("the fresh preview carries the stale digest, so a retry would refuse forever")
	}
	if maintenanceSubject(t, f, first) != "" || maintenanceSubject(t, f, second) != "" {
		t.Fatal("a refused confirm wrote a subject")
	}

	// The pre-edit backup no longer covers this database at or after the preview's
	// Generation, so it is refused as stale even with the fresh digest: a recovery path
	// that predates the bytes a repair is about to change is not a recovery path.
	staleBackup := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "apply-5b", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		PreviewDigest: refused.PreviewDigest, BackupReceiptID: backup})
	if staleBackup.Gate != maintenanceGateBackupReceipt || staleBackup.BackupVerify != "stale" {
		t.Fatalf("stale-backup confirm = gate %q verify %q, want backup_receipt / stale",
			staleBackup.Gate, staleBackup.BackupVerify)
	}
	if maintenanceSubject(t, f, first) != "" {
		t.Fatal("a confirm with a stale backup receipt wrote a subject")
	}

	// A fresh backup plus the fresh preview the refusal handed back is what works.
	applied := f.repair(seam.PalaceMaintenanceRepairRequest{CommandID: "apply-6", Database: "main",
		Action: seam.PalaceMaintenanceActionRepairSubjects, DryRun: false, Confirm: true,
		PreviewDigest: refused.PreviewDigest, BackupReceiptID: f.backupReceiptID()})
	if applied.Outcome != seam.PalaceMaintenanceOutcomeApplied || applied.Repaired != 2 {
		t.Fatalf("fresh-preview confirm = %+v, want both targets repaired", applied)
	}
	if maintenanceSubject(t, f, first) == "" || maintenanceSubject(t, f, second) == "" {
		t.Fatal("the fresh-preview confirm did not fill both subjects")
	}
}

// An unknown action and an unqualified database refuse before anything is acquired.
func TestRepairPalaceRefusesInvalidRequests(t *testing.T) {
	f := newMaintenanceFixture(t)
	if _, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects}); err == nil {
		t.Fatal("a repair with no command id was accepted")
	}
	if _, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		CommandID: "x", Action: seam.PalaceMaintenanceActionRepairSubjects}); err == nil {
		t.Fatal("a repair with no database was accepted")
	}
	if _, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		CommandID: "x", Database: "main", Action: "delete_everything"}); err == nil {
		t.Fatal("an unknown repair action was accepted")
	}
}

// The mechanical fallback is deterministic, marked machine-derived, word-boundary
// backed off, and has an explicit marker for empty content. It never summarizes:
// this path has no model access.
func TestMaintenanceDeriveSubjectIsMechanicalAndMarked(t *testing.T) {
	if got := maintenanceDeriveSubject(""); got != maintenanceAutoSubjectPrefix+"(empty content)" {
		t.Fatalf("empty content = %q, want the explicit marker", got)
	}
	if got := maintenanceDeriveSubject("  two   spaces collapsed  "); got != maintenanceAutoSubjectPrefix+"two spaces collapsed" {
		t.Fatalf("short content = %q, want the collapsed body behind the marker", got)
	}
	long := "alpha bravo charlie delta echo foxtrot golf hotel india juliett kilo lima mike november oscar"
	got := maintenanceDeriveSubject(long)
	if len([]rune(got)) > len(maintenanceAutoSubjectPrefix)+maintenanceAutoSubjectRunes+1 {
		t.Fatalf("long content = %q, longer than the bound", got)
	}
	if got != maintenanceDeriveSubject(long) {
		t.Fatal("the fallback is not deterministic")
	}
}
