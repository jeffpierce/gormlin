package palace

// backup.go — Store's implementation of seam.PalaceBackupService: the
// commands gormlin.palace.backup.mutate.v1 (backup, restore, rehearse) and
// the queries gormlin.palace.backup.list.v1 and .verify.v1
// (contracts/catalog/palace-backup.v1.md). The Store is the only writer;
// there is no second copier and no SQLite mirror. W-native, not ported: the
// quarry has no receipt, no command identity and no idempotent replay for
// backup at all (see backup_structure.go for this subsystem's one named
// exception to "no file here is a port").

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.PalaceBackupService = (*Store)(nil)

// Backup copies the named databases' current durable bytes plus the catalog
// into one new set, verifies each by reload, and records one receipt.
func (s *Store) Backup(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	in.Action = "backup"
	writer := s.writerStamp(ctx, "Backup")
	if err := validBackupMutation(in); err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	databases, err := normalizedDatabases(in.Databases)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	requestDigest := backupRequestDigest(in)
	if replayed, ok, err := s.backupReplay(in.CommandID, requestDigest, writer); err != nil {
		return seam.PalaceBackupReceipt{}, err
	} else if ok {
		return backupReceiptToWire(replayed, true), nil
	}

	return s.backupV2(ctx, in, writer, requestDigest, databases)
}

// Restore reconstructs a named set into an empty target directory. v1 is
// rehearsal-only (ruling 15): the live store is never opened for writing.
func (s *Store) Restore(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	in.Action = "restore"
	writer := s.writerStamp(ctx, "Restore")
	if err := validBackupMutation(in); err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	requestDigest := backupRequestDigest(in)
	if replayed, ok, err := s.backupReplay(in.CommandID, requestDigest, writer); err != nil {
		return seam.PalaceBackupReceipt{}, err
	} else if ok {
		return backupReceiptToWire(replayed, true), nil
	}
	source, found, err := s.backupLedgerBySetID(in.SetID)
	if err != nil {
		return seam.PalaceBackupReceipt{}, backupUnreadableError("the Palace backup ledger is unreadable")
	}
	if !found {
		return seam.PalaceBackupReceipt{}, backupSetNotFoundError(in.SetID)
	}
	result, err := s.restoreSetInto(source, in.TargetDir)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	receipt := backupReceipt{CommandID: in.CommandID, RequestDigest: requestDigest, Action: "restore", SetID: source.SetID,
		FormatVersion: source.FormatVersion, ManifestDigest: source.ManifestDigest,
		Databases: source.Databases, Artifacts: source.Artifacts, ByteDigest: result.byteDigest, StructureDigest: result.structureDigest,
		Counts: result.counts, VerifyOK: result.ok, VerifyCause: result.cause, MismatchKeys: result.mismatchKeys,
		FirstDiffMemoryID: result.firstDiffMemoryID, FirstDiffEdge: result.firstDiffEdge, TargetPath: in.TargetDir, SavedAt: backupNow()}
	if err := s.backupLedgerRecord(receipt, writer); err != nil {
		return seam.PalaceBackupReceipt{}, backupConflictError("the Palace restore receipt could not be persisted")
	}
	s.backupDiagnostic("info", "palace_restore", receipt, ternary(result.ok, "ok", "mismatch"), result.cause)
	return backupReceiptToWire(receipt, false), nil
}

// Rehearse backs up the named (current) databases and reconstructs that set
// twice, to prove the structure digest is stable across two independent
// reconstructions.
func (s *Store) Rehearse(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	in.Action = "rehearse"
	writer := s.writerStamp(ctx, "Rehearse")
	if err := validBackupMutation(in); err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	databases, err := normalizedDatabases(in.Databases)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	requestDigest := backupRequestDigest(in)
	if replayed, ok, err := s.backupReplay(in.CommandID, requestDigest, writer); err != nil {
		return seam.PalaceBackupReceipt{}, err
	} else if ok {
		return backupReceiptToWire(replayed, true), nil
	}

	return s.rehearseV2(ctx, in, writer, requestDigest, databases)
}

// ListBackups reports every recorded set; it never implies a fresh
// verification.
func (s *Store) ListBackups(_ context.Context, in seam.PalaceBackupListQuery) (seam.PalaceBackupListResult, error) {
	all, err := s.backupLedgerAll()
	if err != nil {
		return seam.PalaceBackupListResult{}, backupUnreadableError("the Palace backup ledger is unreadable")
	}
	sort.Slice(all, func(i, j int) bool { return all[i].SavedAt > all[j].SavedAt })
	out := make([]seam.PalaceBackupSetSummary, 0, len(all))
	for _, receipt := range all {
		if in.Database != "" && !receiptNamesDatabase(receipt, in.Database) {
			continue
		}
		out = append(out, backupSummaryToWire(receipt))
	}
	return seam.PalaceBackupListResult{Sets: out}, nil
}

// VerifyBackup re-runs decode and digest comparison against a recorded set
// and writes nothing to either path.
func (s *Store) VerifyBackup(_ context.Context, in seam.PalaceBackupVerifyQuery) (seam.PalaceBackupVerifyResult, error) {
	if err := requireSetID(in.SetID); err != nil {
		return seam.PalaceBackupVerifyResult{}, err
	}
	receipt, found, err := s.backupLedgerBySetID(in.SetID)
	if err != nil {
		return seam.PalaceBackupVerifyResult{}, backupUnreadableError("the Palace backup ledger is unreadable")
	}
	if !found {
		return seam.PalaceBackupVerifyResult{}, backupSetNotFoundError(in.SetID)
	}
	ok, cause, mismatchKeys, byteDigest, structureDigest, counts, err := s.verifySetAgainstReceipt(receipt)
	if err != nil {
		return seam.PalaceBackupVerifyResult{}, err
	}
	databases := make([]string, 0, len(receipt.Databases))
	for _, db := range receipt.Databases {
		databases = append(databases, db.Database)
	}
	s.backupDiagnostic("info", "palace_backup_verify", receipt, ternary(ok, "ok", "refused"), cause)
	return seam.PalaceBackupVerifyResult{SetID: receipt.SetID, Databases: databases, ByteDigest: byteDigest,
		StructureDigest: structureDigest, Counts: countsToWire(counts), OK: ok, Cause: cause, MismatchKeys: mismatchKeys,
		VerifiedAt: backupNow()}, nil
}

// backupReplay is the "under the Store's owner lock, the same database set
// plus command id plus exact normalized request digest replays the original
// receipt before any generation check" rule. The ledger's own mutex is the
// owner lock here (backup_ledger.go); it never runs the copy or decode work.
func (s *Store) backupReplay(commandID, requestDigest string, writer seam.WriterStamp) (backupReceipt, bool, error) {
	existing, found, err := s.backupLedgerLookup(commandID, writer)
	if err != nil {
		return backupReceipt{}, false, backupLedgerFailure(err)
	}
	if !found {
		return backupReceipt{}, false, nil
	}
	if existing.RequestDigest != requestDigest {
		return backupReceipt{}, false, backupConflictError("the Palace backup command id conflicts with a different prior request")
	}
	return existing, true, nil
}

func receiptNamesDatabase(receipt backupReceipt, database string) bool {
	for _, db := range receipt.Databases {
		if db.Database == database {
			return true
		}
	}
	return false
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func (s *Store) backupDiagnostic(level, op string, receipt backupReceipt, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace.backup", "operation", op, "command_id", receipt.CommandID, "set_id", receipt.SetID,
		"action", receipt.Action, "databases", len(receipt.Databases), "byte_digest", shortDigest(receipt.ByteDigest),
		"structure_digest", shortDigest(receipt.StructureDigest), "outcome", outcome, "cause", cause}
	if level == "warn" {
		s.log.Warn("palace backup", args...)
		return
	}
	s.log.Info("palace backup", args...)
}

func shortDigest(digest string) string {
	if len(digest) > 8 {
		return digest[:8]
	}
	return digest
}
