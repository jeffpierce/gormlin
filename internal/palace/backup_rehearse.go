package palace

// backup_rehearse.go — restore (rehearsal-only in v1, ruling 15) and
// rehearse. Behavioral reference only, no quarry code lifted, so no
// provenance header (see backup_structure.go for the one file in this
// subsystem that does carry one). The quarry's `prepareRestoreDir` rules are
// kept in effect — target absolute, outside the store root, a real
// directory, symlink refused, empty or nonexistent — reimplemented here
// against W's own Store directory rather than transplanted, and the
// quarry's separate allowance for backups living inside the *source* root is
// kept: isolation comes from decoding into a detached snapshot never
// published into the Store's engine map, not from a directory topology rule.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// prepareEmptyTargetDir validates and, if absent, creates an install target:
// absolute, outside storeDir, a real directory (never a symlink), and empty
// or nonexistent. It never touches storeDir itself.
func prepareEmptyTargetDir(storeDir, target string) error {
	if target == "" || !filepath.IsAbs(target) {
		return backupTargetError("the restore or rehearsal target path must be absolute")
	}
	storeReal, err := filepath.EvalSymlinks(storeDir)
	if err != nil {
		storeReal = filepath.Clean(storeDir)
	}
	parent := filepath.Dir(target)
	if info, statErr := os.Lstat(parent); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return backupTargetError("the restore or rehearsal target's parent directory is a symlink")
	}
	targetClean := filepath.Clean(target)
	rel, relErr := filepath.Rel(storeReal, targetClean)
	if relErr == nil && (rel == "." || !strings.HasPrefix(rel, "..")) {
		return backupTargetError("the restore or rehearsal target must be outside the store root")
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return os.MkdirAll(target, 0o755)
	}
	if err != nil {
		return backupTargetError(fmt.Sprintf("inspect restore or rehearsal target: %v", err))
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return backupTargetError("the restore or rehearsal target is not a real directory")
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return backupTargetError(fmt.Sprintf("read restore or rehearsal target: %v", err))
	}
	if len(entries) != 0 {
		return backupTargetError("the restore or rehearsal target is not empty")
	}
	return nil
}

// installArtifacts writes each artifact's exact raw bytes into targetDir,
// never re-encoding, matching how a backup set itself is written.
func installArtifacts(targetDir string, raws map[string][]byte) error {
	for database, raw := range raws {
		dst := filepath.Join(targetDir, database+".gob")
		if _, err := writeArtifactBytes(dst, raw); err != nil {
			return err
		}
	}
	return nil
}

// restoreResult is what restoreSetInto reports; backup.go turns it into a
// receipt.
type restoreResult struct {
	byteDigest, structureDigest string
	counts                      backupCounts
	ok                          bool
	cause                       string
	mismatchKeys                []string
	firstDiffMemoryID           *int64
	firstDiffEdge               *PalaceBackupEdgeTripleLocal
}

// restoreSetInto reconstructs one recorded set into targetDir and compares
// the installed artifacts against the source set with the same two digests
// and count set the backup itself computed. Every named database must
// already be catalogued (ruling 18: there is no flag that creates one); the
// live store is never opened for writing and no in-memory snapshot is
// swapped — v1 restore writes only into targetDir.
func (s *Store) restoreSetInto(receipt backupReceipt, targetDir string) (restoreResult, error) {
	databases := make([]string, 0, len(receipt.Databases))
	s.mu.RLock()
	for _, db := range receipt.Databases {
		if _, ok := s.catalog[db.Database]; !ok {
			s.mu.RUnlock()
			return restoreResult{}, backupUncatalogedError(db.Database)
		}
		databases = append(databases, db.Database)
	}
	s.mu.RUnlock()

	sourceDir := s.backupSetDir(receipt.SetID)
	if receipt.FormatVersion == backupV2FormatVersion {
		return restoreV2SetInto(sourceDir, s.dir, receipt, targetDir, databases)
	}
	sourceSnaps, sourceRaws, err := readSetArtifacts(sourceDir, databases)
	if err != nil {
		return restoreResult{}, err
	}
	if err := prepareEmptyTargetDir(s.dir, targetDir); err != nil {
		return restoreResult{}, err
	}
	if err := installArtifacts(targetDir, sourceRaws); err != nil {
		return restoreResult{}, err
	}
	// The catalog rides along so a store can actually be opened against
	// targetDir (the witness plan's step 5), even though it never enters the
	// digest or count comparison below — that comparison is per-database
	// decoded state, and the catalog restore is out of scope in v1 and under
	// the reserved live-restore amendment alike.
	if catalogRaw, err := os.ReadFile(filepath.Join(sourceDir, "_gormlin-meta.gob")); err == nil {
		_, _ = writeArtifactBytes(filepath.Join(targetDir, "_gormlin-meta.gob"), catalogRaw)
	}
	restoredSnaps, restoredRaws, err := readSetArtifacts(targetDir, databases)
	if err != nil {
		return restoreResult{}, err
	}

	sourceByte, sourceStruct, sourceCounts := setLevelDigests(sourceRaws, sourceSnaps)
	restoredByte, restoredStruct, restoredCounts := setLevelDigests(restoredRaws, restoredSnaps)

	result := restoreResult{byteDigest: restoredByte, structureDigest: restoredStruct, counts: restoredCounts}
	result.mismatchKeys = compareCounts(sourceCounts, restoredCounts)
	if sourceByte != restoredByte {
		result.mismatchKeys = append(result.mismatchKeys, "byte_digest")
	}
	if sourceStruct != restoredStruct {
		result.mismatchKeys = append(result.mismatchKeys, "structure_digest")
	}
	if len(result.mismatchKeys) > 0 {
		result.cause = "backup_set_mismatch"
		for _, database := range databases {
			if id, edge := firstDifference(sourceSnaps[database], restoredSnaps[database]); id != nil || edge != nil {
				result.firstDiffMemoryID, result.firstDiffEdge = id, edge
				break
			}
		}
		return result, nil
	}
	result.ok = true
	return result, nil
}

// rehearseTwice performs restoreSetInto twice, into targetDir/run-1 and
// targetDir/run-2, and reports whether the structure digest is stable across
// both independent reconstructions — what a migration rehearsal calls before
// a schema or embedding change.
func (s *Store) rehearseTwice(receipt backupReceipt, targetDir string) (restoreResult, restoreResult, error) {
	first, err := s.restoreSetInto(receipt, filepath.Join(targetDir, "run-1"))
	if err != nil {
		return restoreResult{}, restoreResult{}, err
	}
	second, err := s.restoreSetInto(receipt, filepath.Join(targetDir, "run-2"))
	if err != nil {
		return first, restoreResult{}, err
	}
	if first.structureDigest != second.structureDigest {
		second.ok = false
		second.cause = "backup_decode_inconsistent"
		second.mismatchKeys = append(second.mismatchKeys, "structure_digest")
	}
	return first, second, nil
}
