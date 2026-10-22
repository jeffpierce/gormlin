package palace

// maintenance_repair.go — W-native, byte-owning. Reference only:
// internal/agent/tools/palace/palace_maintenance.go (maintenanceRepairSubjects,
// maintenancePruneEdges, deriveSubject, mutationRequested). The port manifest marks
// this row W-native with the quarry as behavioral reference for the MECHANICAL
// SUBJECT DERIVATION and the dry-run/confirm shape only; W adds a third gate
// (preview_digest), a fourth (a verified backup receipt), one atomic
// clone-flush-replace per command and a durable receipt the quarry never had.
//
// FOUR GATES THAT MUST AGREE. A write happens only when dry_run is explicitly
// false, confirm explicitly true, preview_digest matches a preview this Store
// computed, and backup_receipt_id names a backup receipt this Store holds whose
// verify outcome is ok and whose set covers this database at or after the preview's
// Generation. That is deliberate: a caller flipping one by habit, truncation or a
// hallucinated partial call lands on another preview instead of on the bytes, and a
// repair can never run without a recovery path. A backup receipt that FAILED
// verification refuses exactly as a missing one does, because a broken recovery
// path that looks fine is the more dangerous of the two. Any disagreement is a
// preview naming the gate that held.
//
// ADD-ONLY, BY RULING 14. Until backup has a witnessed receipt the v1 repair set
// writes only absent data: repair_subjects fills an EMPTY Subject and appends a
// timestamped marker to SourceContext, and writes no other field. It never
// overwrites a non-empty Subject and never invents a summary — this path has no
// model access, so the only honest fallback is "here is literally how this memory
// starts." v1 never deletes and never prunes; a future prune moves rows to retired/
// (ruling 17), and prune_edges is report-only for the same reason the quarry gave:
// an intra-database dangling row should not exist, and repairing one without
// knowing how it appeared masks a defect instead of curing it.
//
// Out of scope here, with named owners: the quarry's cross-database prune
// (palace-crosslink.v1.md), its BackupDB/BackupMeta calls (palace-backup.v1.md) and
// its vector-threshold duplicate scan (palace-similarity.v1.md).

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maintenanceAutoSubjectPrefix and maintenanceAutoSubjectRunes are the quarry's
	// marker and length unchanged: the derived subject is tagged as
	// machine-derived rather than authored, and is the content's first ~80 runes
	// backed off to a word boundary.
	maintenanceAutoSubjectPrefix = "[auto-subject] "
	maintenanceAutoSubjectRunes  = 80

	// maintenanceReceiptFamily is this command's receipt family in the Store's
	// MaintenanceReceipts map (ruling 42), bounded by
	// contracts/catalog/command-receipt-retention.v1.md.
	maintenanceReceiptFamily = "maintenance_repair"
)

// Gate tokens an operator surface reads to tell a caller which gate held.
const (
	maintenanceGateDryRun        = "dry_run"
	maintenanceGateConfirm       = "confirm"
	maintenanceGatePreviewDigest = "preview_digest"
	maintenanceGateBackupReceipt = "backup_receipt"
)

// RepairPalace is gormlin.palace.maintenance.repair.v1. A preview writes nothing
// and leaves no artifact; a confirmed write is atomic in one cloned snapshot.
func (m *MaintenanceService) RepairPalace(ctx context.Context, in seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	if m == nil || m.store == nil || m.source == nil {
		return seam.PalaceMaintenanceRepairReceipt{}, projectionUnavailable(
			"The Palace maintenance service is unavailable.", CauseProjectionUnavailable)
	}
	if err := maintenanceValidRepair(in); err != nil {
		return seam.PalaceMaintenanceRepairReceipt{}, err
	}
	digest := maintenanceRequestDigest(in)

	// Replay before any freshness or gate check, as the memory and graph commands
	// do: an exact repeat of a persisted command returns its original receipt with
	// no second effect, including after a reopen.
	writer := m.store.writerStamp(ctx, "RepairPalace")
	stored, found := m.store.lookupMaintenanceReceipt(in.Database, in.CommandID, writer)
	if found == receiptLegacy {
		return seam.PalaceMaintenanceRepairReceipt{}, m.store.legacyReceiptRefusal("maintenance", in.Database, in.CommandID, writer)
	}
	if found == receiptHit {
		if stored.RequestDigest != digest || stored.Family != maintenanceReceiptFamily || stored.Action != in.Action {
			return seam.PalaceMaintenanceRepairReceipt{}, projectionError(seam.CodeCommitConflict,
				seam.PhaseReconciliation, seam.RetryReconcileFirst,
				"The maintenance repair command conflicts with an existing receipt.", "command_payload_conflict")
		}
		m.log.Info("palace maintenance repair replayed", "module", "palace", "op", "maintenance_repair",
			"command", in.CommandID, "db", in.Database, "outcome", "replayed", "receipt", stored.CommandID,
			"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "stored_writer", storedPrincipal(stored.Writer))
		return seam.PalaceMaintenanceRepairReceipt{CommandID: stored.CommandID, Database: stored.Database,
			Action: stored.Action, Outcome: seam.PalaceMaintenanceOutcomeReplayed, Cause: stored.Cause,
			Replayed: true, RequestDigest: stored.RequestDigest, SavedAt: stored.SavedAt,
			DryRun: in.DryRun, Confirm: in.Confirm, AddOnly: true}, nil
	}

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

	receipt := plan.receipt(in, digest)
	if gate, cause := m.repairGate(in, plan, writer); gate != "" {
		receipt.Outcome, receipt.Gate, receipt.Cause = seam.PalaceMaintenanceOutcomePreview, gate, cause
		if gate == maintenanceGateBackupReceipt {
			receipt.BackupVerify = cause
		}
		m.log.Info("palace maintenance repair preview", "module", "palace", "op", "maintenance_repair",
			"command", in.CommandID, "digest", projectionDigestPrefix(digest), "db", in.Database,
			"action", in.Action, "dry_run", in.DryRun, "confirm", in.Confirm,
			"preview_digest", projectionDigestPrefix(plan.previewDigest), "gen_seq", generation.Sequence,
			"planned", receipt.Planned, "would_repair", receipt.WouldRepair, "skipped", receipt.Skipped,
			"gate", gate, "cause", cause, "outcome", "preview")
		return receipt, nil
	}
	return m.repairApply(ctx, in, digest, plan, generation, writer)
}
