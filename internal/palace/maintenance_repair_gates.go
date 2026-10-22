package palace

// maintenance_repair_gates.go — W-native. Named split of maintenance_repair.go at a
// function boundary for CLAUDE.md's 300-line bound: this file carries the four gates
// and the backup-receipt coverage check, maintenance_repair.go carries the command
// and the one atomic write. Same header: see maintenance_repair.go, including why
// four gates that must agree is deliberate.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// repairGate returns the first gate that held, or "" when all four agree. Order is
// the caller's own flags first, then the preview, then the backup receipt, so a
// caller that has not asked to write is never told its backup is missing.
func (m *MaintenanceService) repairGate(in seam.PalaceMaintenanceRepairRequest, plan maintenanceRepairPlan, writer seam.WriterStamp) (gate, cause string) {
	if in.Action == seam.PalaceMaintenanceActionPruneEdges {
		// Report-only in v1: there is no write to gate, and the dangling findings
		// are the whole answer.
		return maintenanceGateDryRun, "prune_edges_report_only"
	}
	if in.DryRun {
		return maintenanceGateDryRun, "dry_run_not_false"
	}
	if !in.Confirm {
		return maintenanceGateConfirm, "confirm_not_true"
	}
	if in.PreviewDigest == "" || in.PreviewDigest != plan.previewDigest {
		return maintenanceGatePreviewDigest, "preview_digest_mismatch"
	}
	verify := m.backupCoverage(in.Database, in.BackupReceiptID, plan.generation, writer)
	if verify != "ok" {
		return maintenanceGateBackupReceipt, verify
	}
	return "", ""
}

// backupCoverage reports whether backup_receipt_id names a receipt this Store holds
// whose verify outcome is ok and whose set has the exact same Generation digest
// and is no older than the preview's sequence. Sequence alone is not identity
// across Store reopen. The cause it returns IS the log line's verify field:
// absent, unknown, failed, uncovered or stale.
func (m *MaintenanceService) backupCoverage(database, receiptID string, generation Generation, writer seam.WriterStamp) string {
	if receiptID == "" {
		return "absent"
	}
	stored, ok, err := m.store.backupLedgerFindCommand(receiptID, writer)
	if err != nil {
		return "unreadable"
	}
	if !ok {
		if stored, ok, err = m.store.backupLedgerBySetID(receiptID); err != nil || !ok {
			return "unknown"
		}
	}
	if !stored.VerifyOK {
		return "failed"
	}
	for _, covered := range stored.Databases {
		if covered.Database != database {
			continue
		}
		if covered.GenerationDigest != generation.Digest || covered.GenerationSequence < generation.Sequence {
			return "stale"
		}
		return "ok"
	}
	return "uncovered"
}

// repairApply performs the one atomic write: clone the snapshot, apply every
// eligible add-only change and the receipt together, swap the pointer, persist, and
// put the previous snapshot back if the persist fails. The live snapshot is never
// mutated before persistence. A target whose updated_at moved since the preview is a
// NAMED stale skip inside an otherwise successful command, never a silent overwrite.
func (m *MaintenanceService) repairApply(ctx context.Context, in seam.PalaceMaintenanceRepairRequest,
	digest string, plan maintenanceRepairPlan, generation Generation, writer seam.WriterStamp) (seam.PalaceMaintenanceRepairReceipt, error) {
	if err := ctx.Err(); err != nil {
		return seam.PalaceMaintenanceRepairReceipt{}, err
	}
	receipt := plan.receipt(in, digest)
	now := time.Now().UTC()

	m.store.mu.Lock()
	engine, err := m.store.readExistingEngineLocked(in.Database)
	if err != nil {
		m.store.mu.Unlock()
		return seam.PalaceMaintenanceRepairReceipt{}, projectionUnavailable(
			"The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	if engine.GraphRevision != generation.GraphRevision {
		m.store.mu.Unlock()
		return seam.PalaceMaintenanceRepairReceipt{}, projectionError(seam.CodeGenerationStale,
			seam.PhaseValidation, seam.RetryReconcileFirst,
			"The Palace snapshot moved since the preview. Take a fresh preview.", CauseProjectionStale)
	}
	candidate := cloneSnapshot(engine)
	targets := make([]seam.PalaceMaintenanceRepairTarget, 0, len(plan.targets))
	for _, planned := range plan.targets {
		target := planned
		if target.Disposition != seam.PalaceMaintenanceDispositionWouldRepair {
			targets = append(targets, target)
			continue
		}
		current := candidate.Memories[target.MemoryID]
		switch {
		case current == nil:
			target.Disposition, target.Reason = seam.PalaceMaintenanceDispositionNotFound,
				"the memory is no longer in the database"
			receipt.Skipped++
		case current.UpdatedAt.UTC().Format(time.RFC3339Nano) != target.ObservedUpdated:
			target.Disposition, target.Reason = seam.PalaceMaintenanceDispositionStale,
				"the memory changed since the preview; nothing was overwritten"
			receipt.Stale++
		case current.Subject != "":
			// Add-only: a Subject that filled in between preview and confirm is
			// never overwritten (ruling 14).
			target.Disposition, target.Reason = seam.PalaceMaintenanceDispositionSkipped,
				"subject is not empty — repair_subjects only fills an empty subject, never overwrites one"
			receipt.Skipped++
		default:
			updated := detached(*current)
			updated.Subject = target.ProposedSubject
			updated.SourceContext = maintenanceRepairMarker(updated.SourceContext, now)
			updated.UpdatedAt, updated.UpdatedBy = now, stampPtr(writer)
			candidate.Memories[updated.ID] = &updated
			target.Disposition = seam.PalaceMaintenanceDispositionRepaired
			// Re-embedding after a subject repair is best-effort and belongs to
			// the index owner's backfill: this command persists the repair and
			// never presents an obsolete vector as current, so the stale vector
			// and its model stamp are cleared rather than left claiming to
			// describe the new subject.
			updated.Vector = nil
			updated.EmbedModel, updated.EmbedModelVersion, updated.EmbedModelDigest = "", "", ""
			target.Reembedded = false
			receipt.Repaired++
		}
		targets = append(targets, target)
	}
	receipt.Targets = targets

	stored := maintenanceReceipt{CommandID: in.CommandID, RequestDigest: digest, Database: in.Database,
		Family: maintenanceReceiptFamily, Action: in.Action, Outcome: seam.PalaceMaintenanceOutcomeApplied,
		Cause: "repair_persisted", SavedAt: now.Format(time.RFC3339Nano), Writer: stampPtr(writer)}
	if candidate.MaintenanceReceipts == nil {
		candidate.MaintenanceReceipts = map[string]maintenanceReceipt{}
	}
	candidate.MaintenanceReceipts[maintenanceReceiptKey(stored)] = stored
	evictMaintenanceFamily(candidate.MaintenanceReceipts, maintenanceReceiptFamily, maintenanceReceiptKey(stored), now)

	m.store.engines[in.Database] = candidate
	if err := m.store.saveSnapshotLocked(in.Database); err != nil {
		m.store.engines[in.Database] = engine
		m.store.mu.Unlock()
		return seam.PalaceMaintenanceRepairReceipt{}, projectionError(seam.CodeCommitConflict,
			seam.PhaseCommit, seam.RetryReconcileFirst,
			"The Palace repair could not be persisted.", "snapshot_save_failed")
	}
	m.store.mu.Unlock()

	receipt.Outcome, receipt.SavedAt = seam.PalaceMaintenanceOutcomeApplied, stored.SavedAt
	receipt.BackupReceiptID, receipt.BackupVerify = in.BackupReceiptID, "ok"
	next, err := m.source.CurrentGeneration(ctx, in.Database)
	if err == nil {
		wire := maintenanceGenerationWire(next)
		receipt.NextGeneration = &wire
	}
	// A repair changes memory rows, so every projection built on this database's
	// previous Generation is discarded rather than left answering as ready.
	m.authority.Discard(in.Database)

	m.log.Info("palace maintenance repair applied", "module", "palace", "op", "maintenance_repair",
		"command", in.CommandID, "digest", projectionDigestPrefix(digest), "db", in.Database,
		"action", in.Action, "dry_run", in.DryRun, "confirm", in.Confirm,
		"preview_digest", projectionDigestPrefix(plan.previewDigest),
		"gen_seq", generation.Sequence, "next_gen_seq", next.Sequence, "planned", receipt.Planned,
		"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
		"repaired", receipt.Repaired, "skipped", receipt.Skipped, "stale", receipt.Stale,
		"reembed_failed", receipt.ReembedFailed, "receipt", stored.CommandID,
		"backup_receipt", in.BackupReceiptID, "outcome", "ok")
	return receipt, nil
}

// maintenanceRepairMarker appends the timestamped repair marker to an existing
// SourceContext. Appending, never replacing: the memory's own provenance text is
// not this command's to remove.
func maintenanceRepairMarker(existing string, at time.Time) string {
	marker := fmt.Sprintf("[palace_maintenance repair_subjects %s]", at.Format(time.RFC3339))
	if existing == "" {
		return marker
	}
	return existing + " " + marker
}

// maintenanceValidRepair refuses an invalid request before anything is acquired.
func maintenanceValidRepair(in seam.PalaceMaintenanceRepairRequest) error {
	if in.CommandID == "" || len([]byte(in.CommandID)) > maxMemoryCommandID {
		return projectionRefused("The Palace repair requires a command id.", "command_id_invalid")
	}
	if in.Database == "" || !validName(in.Database) {
		return projectionRefused("The Palace repair requires an explicitly named database.", "database_unqualified")
	}
	switch in.Action {
	case seam.PalaceMaintenanceActionRepairSubjects, seam.PalaceMaintenanceActionPruneEdges:
	default:
		return projectionRefused("The Palace repair action is unknown.", "action_unknown")
	}
	if len(in.IDs) > seam.PalaceMaintenanceAuditFindingPageBound {
		return projectionRefused("The Palace repair id list exceeds its bound.", "ids_out_of_range")
	}
	return nil
}

// maintenanceRequestDigest is the SHA-256 of the exact normalized typed request,
// the same command identity the memory and graph commands use.
func maintenanceRequestDigest(in seam.PalaceMaintenanceRepairRequest) string {
	ids := append([]int64(nil), in.IDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var builder strings.Builder
	for _, part := range []string{in.CommandID, in.Database, in.Action,
		fmt.Sprintf("%t", in.DryRun), fmt.Sprintf("%t", in.Confirm), in.BackupReceiptID} {
		builder.WriteString(part)
		builder.WriteByte(0)
	}
	for _, id := range ids {
		builder.WriteString(fmt.Sprintf("%d", id))
		builder.WriteByte(0)
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(sum[:])
}
