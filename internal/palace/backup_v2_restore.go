package palace

import (
	"os"
	"path/filepath"
)

func restoreV2SetInto(sourceDir, storeDir string, receipt backupReceipt, targetDir string, databases []string) (restoreResult, error) {
	_, _, sourceSnaps, sourceRaws, err := readVerifiedV2Set(sourceDir, receipt)
	if err != nil {
		return restoreResult{}, err
	}
	if err := prepareEmptyTargetDir(storeDir, targetDir); err != nil {
		return restoreResult{}, err
	}
	for name, raw := range sourceRaws {
		if _, err := writeBackupV2Artifact(filepath.Join(targetDir, name), raw); err != nil {
			return restoreResult{}, err
		}
	}
	manifestRaw, err := os.ReadFile(filepath.Join(sourceDir, backupV2ManifestName))
	if err != nil {
		return restoreResult{}, backupUnreadableError("the Palace backup manifest is unreadable")
	}
	if _, err := writeBackupV2Artifact(filepath.Join(targetDir, backupV2ManifestName), manifestRaw); err != nil {
		return restoreResult{}, err
	}
	if err := syncStoreDir(targetDir); err != nil {
		return restoreResult{}, backupConflictError("the restored Palace backup set could not be synchronized")
	}
	_, _, restoredSnaps, restoredRaws, err := readVerifiedV2Set(targetDir, receipt)
	if err != nil {
		return restoreResult{}, err
	}
	if len(restoredSnaps) != len(databases) {
		return restoreResult{}, backupIdentityError()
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
	if len(result.mismatchKeys) != 0 {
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
