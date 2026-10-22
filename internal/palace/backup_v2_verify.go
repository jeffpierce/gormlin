package palace

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func readVerifiedV2Set(setDir string, receipt backupReceipt) (backupV2Manifest, map[string]journalArtifactSet, map[string]*snapshotData, map[string][]byte, error) {
	manifestRaw, err := os.ReadFile(filepath.Join(setDir, backupV2ManifestName))
	if err != nil {
		return backupV2Manifest{}, nil, nil, nil, backupUnreadableError("the Palace backup manifest is unreadable")
	}
	if backupV2Digest(manifestRaw) != receipt.ManifestDigest {
		return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
	}
	manifest, err := decodeBackupV2Manifest(manifestRaw)
	if err != nil || !equalBackupV2Artifacts(receipt.Artifacts, manifest.Artifacts) {
		return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
	}
	entries, err := os.ReadDir(setDir)
	if err != nil {
		return backupV2Manifest{}, nil, nil, nil, backupUnreadableError("the Palace backup set directory is unreadable")
	}
	expected := map[string]bool{backupV2ManifestName: true}
	databaseNames := make(map[string]bool, len(manifest.Databases))
	fileNames := make(map[string]bool, len(manifest.Artifacts))
	for _, row := range manifest.Databases {
		if !validName(row.Database) || databaseNames[row.Database] {
			return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
		}
		databaseNames[row.Database] = true
	}
	catalogCount := 0
	for _, item := range manifest.Artifacts {
		if !validateBackupV2ArtifactName(item.Database, item.FileName) || fileNames[item.FileName] {
			return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
		}
		fileNames[item.FileName] = true
		if item.Database == "" {
			catalogCount++
		} else if !databaseNames[item.Database] {
			return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
		}
		expected[item.FileName] = true
	}
	if catalogCount != 1 {
		return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
	}
	if len(entries) != len(expected) {
		return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
	}
	for _, entry := range entries {
		info, statErr := entry.Info()
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || statErr != nil || !info.Mode().IsRegular() || !expected[entry.Name()] {
			return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
		}
	}
	raws := make(map[string][]byte, len(manifest.Artifacts))
	for _, item := range manifest.Artifacts {
		if item.Bytes > backupMaxArtifactBytes {
			return backupV2Manifest{}, nil, nil, nil, backupBoundError()
		}
		raw, err := readRegularBytes(filepath.Join(setDir, item.FileName))
		if err != nil {
			if causeOf(err) == "backup_bound_exceeded" {
				return backupV2Manifest{}, nil, nil, nil, err
			}
			return backupV2Manifest{}, nil, nil, nil, backupUnreadableError(fmt.Sprintf("artifact %q is unreadable", item.FileName))
		}
		if int64(len(raw)) != item.Bytes || backupV2Digest(raw) != item.SHA256 {
			return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
		}
		raws[item.FileName] = raw
	}
	sets := make(map[string]journalArtifactSet, len(manifest.Databases))
	snapshots := make(map[string]*snapshotData, len(manifest.Databases))
	for _, row := range manifest.Databases {
		if !validName(row.Database) || row.AppliedSequence != row.WALHighestSequence {
			return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
		}
		snapshotRaw, ok := raws[row.Database+".gob"]
		if !ok {
			return backupV2Manifest{}, nil, nil, nil, backupUnreadableError("a Palace snapshot artifact is missing")
		}
		walRaw := raws[row.Database+".gob.wal"]
		if !walRawExists(manifest.Artifacts, row.Database) {
			walRaw = nil
		}
		snap, meta, err := replayJournalArtifacts(snapshotRaw, walRaw, row.Database)
		if err != nil || meta.Database != row.Database || meta.LineageID != row.LineageID ||
			meta.SnapshotSequence != row.SnapshotSequence || meta.WALBaseSequence != row.WALBaseSequence ||
			meta.WALHighestSequence != row.WALHighestSequence {
			return backupV2Manifest{}, nil, nil, nil, backupUndecodableError()
		}
		ensureSnapshotMaps(snap)
		sets[row.Database] = journalArtifactSet{Database: row.Database, SnapshotRaw: snapshotRaw, WALRaw: walRaw, Snapshot: snap, Meta: meta}
		snapshots[row.Database] = snap
	}
	if len(sets) != len(manifest.Databases) || !manifestNamesMatch(receipt.Databases, manifest.Databases, sets) {
		return backupV2Manifest{}, nil, nil, nil, backupIdentityError()
	}
	return manifest, sets, snapshots, raws, nil
}

func walRawExists(artifacts []backupV2Artifact, database string) bool {
	for _, item := range artifacts {
		if item.Database == database && item.FileName == database+".gob.wal" {
			return true
		}
	}
	return false
}

func manifestNamesMatch(receipts []backupDatabaseResult, rows []backupV2DatabaseJournal, sets map[string]journalArtifactSet) bool {
	if len(receipts) != len(rows) {
		return false
	}
	receiptRows := append([]backupDatabaseResult(nil), receipts...)
	sort.Slice(receiptRows, func(i, j int) bool { return receiptRows[i].Database < receiptRows[j].Database })
	sort.Slice(rows, func(i, j int) bool { return rows[i].Database < rows[j].Database })
	for i, row := range rows {
		r := receiptRows[i]
		meta := sets[row.Database].Meta
		if r.Database != row.Database || r.LineageID != meta.LineageID || r.SnapshotSequence != meta.SnapshotSequence ||
			r.AppliedSequence != meta.WALHighestSequence || r.WALBaseSequence != meta.WALBaseSequence ||
			r.WALHighestSequence != meta.WALHighestSequence || r.GenerationDigest != journalGenerationDigest(sets[row.Database].SnapshotRaw, sets[row.Database].WALRaw) {
			return false
		}
	}
	return true
}
