package palace

// backup_verify.go — verify-by-reload, the "the load is the verification"
// rule contracts/catalog/palace-backup.v1.md's "Backup" and "What
// verification compares" sections state. W-native, not ported (see
// backup_structure.go for the one named exception in this subsystem).
//
// Two distinct verifications live here:
//   - readSetArtifacts decodes a set's own files off disk, through the same
//     decodeSnapshotBytes path the live store uses (including the
//     unsigned-edge-class compatibility decode), and fails loudly the moment
//     any artifact will not decode or its identity disagrees with its file
//     name — never a partial, half-decoded set presented as complete.
//   - verifySetAgainstReceipt re-runs that decode against an existing set
//     later (the `verify` query) and compares the freshly computed set-level
//     digests and counts to what the original receipt recorded. It writes to
//     neither path, so a corrupt artifact is caught without ever being
//     copied again.

import (
	"fmt"
	"os"
	"path/filepath"
)

// readSetArtifacts decodes every database file named by databases inside
// setDir. A file that is missing, unreadable or will not decode is
// backup_artifact_undecodable; a decoded snapshot whose own Name disagrees
// with the file it was read from is backup_identity_mismatch — an artifact
// may not be restored into, or reported as, another database.
func readSetArtifacts(setDir string, databases []string) (map[string]*snapshotData, map[string][]byte, error) {
	snaps := make(map[string]*snapshotData, len(databases))
	raws := make(map[string][]byte, len(databases))
	for _, database := range databases {
		path := filepath.Join(setDir, database+".gob")
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, backupUnreadableError(fmt.Sprintf("artifact %q is unreadable: %v", database, err))
		}
		snap, err := decodeSnapshotBytes(raw)
		if err != nil {
			return nil, nil, backupUndecodableError()
		}
		if snap.Name != "" && snap.Name != database {
			return nil, nil, backupIdentityError()
		}
		ensureSnapshotMaps(snap)
		snaps[database] = snap
		raws[database] = raw
	}
	return snaps, raws, nil
}

// setLevelDigests computes the set-level byte and structure digests over
// exactly the artifacts named, each framed name\x00length\x00bytes in
// ascending name (backup_structure.go), and the aggregated count set.
func setLevelDigests(raws map[string][]byte, snaps map[string]*snapshotData) (byteDigest, structureDigest string, counts backupCounts) {
	renders := make(map[string][]byte, len(snaps))
	counts = backupCounts{EdgesByClass: map[EdgeClass]int{}}
	for database, snap := range snaps {
		renders[database] = canonicalRenderDatabase(database, snap)
		counts = addBackupCounts(counts, countSnapshot(snap))
	}
	byteDigest = setStructureDigest(raws)
	structureDigest = setStructureDigest(renders)
	return byteDigest, structureDigest, counts
}

// verifySetAgainstReceipt re-runs verification against a recorded set and
// compares the fresh result to what the receipt already recorded. It never
// writes to either path.
func (s *Store) verifySetAgainstReceipt(receipt backupReceipt) (ok bool, cause string, mismatchKeys []string, byteDigest, structureDigest string, counts backupCounts, err error) {
	setDir := s.backupSetDir(receipt.SetID)
	if receipt.FormatVersion == backupV2FormatVersion {
		_, _, snaps, raws, readErr := readVerifiedV2Set(setDir, receipt)
		if readErr != nil {
			return false, causeOf(readErr), nil, "", "", backupCounts{}, nil
		}
		byteDigest, structureDigest, counts = setLevelDigests(raws, snaps)
		mismatchKeys = compareCounts(receipt.Counts, counts)
		if byteDigest != receipt.ByteDigest {
			mismatchKeys = append(mismatchKeys, "byte_digest")
		}
		if structureDigest != receipt.StructureDigest {
			mismatchKeys = append(mismatchKeys, "structure_digest")
		}
		if len(mismatchKeys) != 0 {
			return false, "backup_set_mismatch", mismatchKeys, byteDigest, structureDigest, counts, nil
		}
		return true, "", nil, byteDigest, structureDigest, counts, nil
	}
	databases := make([]string, 0, len(receipt.Databases))
	for _, db := range receipt.Databases {
		databases = append(databases, db.Database)
	}
	snaps, raws, decodeErr := readSetArtifacts(setDir, databases)
	if decodeErr != nil {
		return false, causeOf(decodeErr), nil, "", "", backupCounts{}, nil
	}
	byteDigest, structureDigest, counts = setLevelDigests(raws, snaps)
	mismatchKeys = compareCounts(receipt.Counts, counts)
	if byteDigest != receipt.ByteDigest {
		mismatchKeys = append(mismatchKeys, "byte_digest")
	}
	if structureDigest != receipt.StructureDigest {
		mismatchKeys = append(mismatchKeys, "structure_digest")
	}
	if byteDigest == receipt.ByteDigest && structureDigest != receipt.StructureDigest {
		// A matching byte digest with a mismatched structure digest is
		// impossible under a deterministic decoder — palace-backup.v1.md's
		// "What verification compares" — and is reported as a decoder
		// defect rather than a bad artifact.
		return false, "backup_decode_inconsistent", mismatchKeys, byteDigest, structureDigest, counts, nil
	}
	if len(mismatchKeys) > 0 {
		return false, "backup_set_mismatch", mismatchKeys, byteDigest, structureDigest, counts, nil
	}
	return true, "", nil, byteDigest, structureDigest, counts, nil
}
