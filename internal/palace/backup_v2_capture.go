package palace

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) backupV2(ctx context.Context, in seam.PalaceBackupMutation, writer seam.WriterStamp, requestDigest string, databases []string) (seam.PalaceBackupReceipt, error) {
	receipt, err := s.captureBackupV2(ctx, in, writer, requestDigest, databases, true)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	s.backupDiagnostic("info", "palace_backup", receipt, "ok", "")
	return backupReceiptToWire(receipt, false), nil
}

func (s *Store) captureBackupV2(ctx context.Context, in seam.PalaceBackupMutation, writer seam.WriterStamp, requestDigest string, databases []string, record bool) (backupReceipt, error) {
	sets, catalog, err := s.backupCaptureJournaled(ctx, databases)
	if err != nil {
		return backupReceipt{}, backupUnavailableError(err)
	}
	now := time.Now().UTC()
	setID := backupSetID(now, requestDigest)
	setDir := s.backupSetDir(setID)
	if err := os.MkdirAll(filepath.Dir(setDir), 0o755); err != nil {
		return backupReceipt{}, backupConflictError("the Palace backup directory could not be created")
	}
	if err := os.Mkdir(setDir, 0o755); err != nil {
		return backupReceipt{}, backupConflictError("the Palace backup set already exists or could not be created")
	}
	manifest, byDatabase, snapshots, rawFiles, manifestDigest, structureDigest, counts, err := manifestFromSets(sets, catalog, setDir)
	if err != nil {
		return backupReceipt{}, err
	}
	byteDigest := setStructureDigest(rawFiles)
	receipt := backupReceipt{CommandID: in.CommandID, RequestDigest: requestDigest, Action: in.Action, SetID: setID,
		FormatVersion: backupV2FormatVersion, ManifestDigest: manifestDigest,
		Databases: backupV2DatabaseResults(manifest, byDatabase, snapshots), Artifacts: backupV2ArtifactRecords(manifest),
		ByteDigest: byteDigest, StructureDigest: structureDigest, Counts: counts, VerifyOK: true, SavedAt: now.Format(time.RFC3339Nano)}
	if record {
		if err := s.backupLedgerRecord(receipt, writer); err != nil {
			return backupReceipt{}, backupConflictError("the Palace backup receipt could not be persisted")
		}
	}
	return receipt, nil
}

func (s *Store) rehearseV2(ctx context.Context, in seam.PalaceBackupMutation, writer seam.WriterStamp, requestDigest string, databases []string) (seam.PalaceBackupReceipt, error) {
	if err := prepareEmptyTargetDir(s.dir, in.TargetDir); err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	// Capture exact files before reconstructing twice; publish the command
	// receipt only after the rehearsal outcome itself is known.
	receipt, err := s.captureBackupV2(ctx, in, writer, requestDigest, databases, false)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	first, second, err := s.rehearseTwice(receipt, in.TargetDir)
	if err != nil {
		return seam.PalaceBackupReceipt{}, err
	}
	receipt.TargetPath = in.TargetDir
	receipt.VerifyOK = first.ok && second.ok
	receipt.VerifyCause = first.cause
	if receipt.VerifyCause == "" {
		receipt.VerifyCause = second.cause
	}
	receipt.MismatchKeys = append(append([]string(nil), first.mismatchKeys...), second.mismatchKeys...)
	receipt.FirstDiffMemoryID = second.firstDiffMemoryID
	receipt.FirstDiffEdge = second.firstDiffEdge
	receipt.SavedAt = backupNow()
	if err := s.backupLedgerRecord(receipt, writer); err != nil {
		return seam.PalaceBackupReceipt{}, backupConflictError("the Palace rehearsal receipt could not be persisted")
	}
	s.backupDiagnostic("info", "palace_rehearse", receipt, ternary(receipt.VerifyOK, "ok", "mismatch"), receipt.VerifyCause)
	return backupReceiptToWire(receipt, false), nil
}
