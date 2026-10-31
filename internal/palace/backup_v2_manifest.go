package palace

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
)

const backupV2FormatVersion = 2
const backupV2ManifestName = "manifest.json"
const backupV2MaxManifestBytes = 4 << 20

type backupV2Manifest struct {
	FormatVersion int                       `json:"format_version"`
	CommandID     string                    `json:"command_id,omitempty"`
	Artifacts     []backupV2Artifact        `json:"artifacts"`
	Databases     []backupV2DatabaseJournal `json:"databases"`
}

type backupV2Artifact struct {
	Database string `json:"database"`
	FileName string `json:"file_name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
}

type backupV2DatabaseJournal struct {
	Database           string `json:"database"`
	LineageID          string `json:"lineage_id"`
	SnapshotSequence   uint64 `json:"snapshot_sequence"`
	AppliedSequence    uint64 `json:"applied_sequence"`
	WALBaseSequence    uint64 `json:"wal_base_sequence"`
	WALHighestSequence uint64 `json:"wal_highest_sequence"`
}

func backupV2Digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hexEncode(sum[:])
}

func decodeBackupV2Manifest(raw []byte) (backupV2Manifest, error) {
	var out backupV2Manifest
	if len(raw) == 0 || len(raw) > backupV2MaxManifestBytes {
		return out, backupUndecodableError()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return out, backupUndecodableError()
	}
	if decoder.Decode(&struct{}{}) != io.EOF || out.FormatVersion != backupV2FormatVersion ||
		len(out.Artifacts) == 0 || len(out.Artifacts) > backupMaxDatabases*2+1 ||
		len(out.Databases) == 0 || len(out.Databases) > backupMaxDatabases {
		return out, backupUndecodableError()
	}
	return out, nil
}

func writeBackupV2Artifact(path string, raw []byte) (backupV2Artifact, error) {
	if int64(len(raw)) > backupMaxArtifactBytes {
		return backupV2Artifact{}, backupBoundError()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return backupV2Artifact{}, backupConflictError("a Palace backup artifact could not be created")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return backupV2Artifact{}, backupConflictError("a Palace backup artifact could not be created")
	}
	_, writeErr := f.Write(raw)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(path)
		return backupV2Artifact{}, backupConflictError("a Palace backup artifact could not be synchronized")
	}
	return backupV2Artifact{FileName: filepath.Base(path), Bytes: int64(len(raw)), SHA256: backupV2Digest(raw)}, nil
}

func backupV2ArtifactRecords(manifest backupV2Manifest) []backupArtifactRecord {
	out := make([]backupArtifactRecord, 0, len(manifest.Artifacts))
	for _, item := range manifest.Artifacts {
		out = append(out, backupArtifactRecord{Database: item.Database, FileName: item.FileName,
			Bytes: item.Bytes, SHA256: item.SHA256})
	}
	return out
}

// backupV2DatabaseResults states each manifest database's identity; the
// generation digest and graph revision are read off the artifacts themselves.
func backupV2DatabaseResults(manifest backupV2Manifest, sets map[string]journalArtifactSet, snapshots map[string]*snapshotData) []backupDatabaseResult {
	rows := append([]backupV2DatabaseJournal(nil), manifest.Databases...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Database < rows[j].Database })
	out := make([]backupDatabaseResult, 0, len(rows))
	for _, row := range rows {
		set, ok := sets[row.Database]
		snap := snapshots[row.Database]
		if !ok || snap == nil {
			continue
		}
		out = append(out, backupDatabaseResult{Database: row.Database,
			GenerationDigest: journalGenerationDigest(set.SnapshotRaw, set.WALRaw), GraphRevision: snap.GraphRevision,
			LineageID: row.LineageID, SnapshotSequence: row.SnapshotSequence, AppliedSequence: row.AppliedSequence,
			WALBaseSequence: row.WALBaseSequence, WALHighestSequence: row.WALHighestSequence})
	}
	return out
}

func validateBackupV2ArtifactName(database, fileName string) bool {
	if database == "" {
		return fileName == "_gormlin-meta.gob"
	}
	return validName(database) && (fileName == database+".gob" || fileName == database+".gob.wal")
}

// validBackupV2Artifacts reports whether every manifest artifact row names an
// allowed file, within the size bound, with a full sha256.
func validBackupV2Artifacts(artifacts []backupV2Artifact) bool {
	for _, row := range artifacts {
		if !validateBackupV2ArtifactName(row.Database, row.FileName) || row.Bytes < 0 || row.Bytes > backupMaxArtifactBytes || len(row.SHA256) != 64 {
			return false
		}
	}
	return true
}

func manifestDatabase(meta journalArtifactMeta) backupV2DatabaseJournal {
	return backupV2DatabaseJournal{Database: meta.Database, LineageID: meta.LineageID,
		SnapshotSequence: meta.SnapshotSequence, AppliedSequence: meta.WALHighestSequence,
		WALBaseSequence: meta.WALBaseSequence, WALHighestSequence: meta.WALHighestSequence}
}

func manifestFromSets(commandID string, sets []journalArtifactSet, catalogRaw []byte, dir string) (backupV2Manifest, map[string]journalArtifactSet, map[string]*snapshotData, map[string][]byte, string, string, backupCounts, error) {
	manifest := backupV2Manifest{FormatVersion: backupV2FormatVersion, CommandID: commandID}
	byDatabase := make(map[string]journalArtifactSet, len(sets))
	snapshots := make(map[string]*snapshotData, len(sets))
	rawFiles := make(map[string][]byte, len(sets)*2+1)
	for _, set := range sets {
		if !validName(set.Database) || byDatabase[set.Database].Database != "" || set.Meta.Database != set.Database || set.Snapshot == nil ||
			set.Generation.Database != set.Database || set.Generation.Digest != journalGenerationDigest(set.SnapshotRaw, set.WALRaw) {
			return manifest, nil, nil, nil, "", "", backupCounts{}, backupIdentityError()
		}
		snap, meta, err := replayJournalArtifacts(set.SnapshotRaw, set.WALRaw, set.Database)
		if err != nil || meta != set.Meta || snap.Name != set.Database || set.Generation.GraphRevision != snap.GraphRevision {
			return manifest, nil, nil, nil, "", "", backupCounts{}, backupUndecodableError()
		}
		ensureSnapshotMaps(snap)
		byDatabase[set.Database], snapshots[set.Database] = set, snap
		manifest.Databases = append(manifest.Databases, manifestDatabase(meta))
		files := []struct {
			name string
			raw  []byte
		}{{set.Database + ".gob", set.SnapshotRaw}}
		if set.WALRaw != nil {
			files = append(files, struct {
				name string
				raw  []byte
			}{set.Database + ".gob.wal", set.WALRaw})
		}
		for _, file := range files {
			artifact, err := writeBackupV2Artifact(filepath.Join(dir, file.name), file.raw)
			if err != nil {
				return manifest, nil, nil, nil, "", "", backupCounts{}, err
			}
			artifact.Database = set.Database
			manifest.Artifacts = append(manifest.Artifacts, artifact)
			rawFiles[file.name] = file.raw
		}
	}
	catalog, err := writeBackupV2Artifact(filepath.Join(dir, "_gormlin-meta.gob"), catalogRaw)
	if err != nil {
		return manifest, nil, nil, nil, "", "", backupCounts{}, err
	}
	manifest.Artifacts = append(manifest.Artifacts, catalog)
	rawFiles[catalog.FileName] = catalogRaw
	sort.Slice(manifest.Databases, func(i, j int) bool { return manifest.Databases[i].Database < manifest.Databases[j].Database })
	sort.Slice(manifest.Artifacts, func(i, j int) bool { return manifest.Artifacts[i].FileName < manifest.Artifacts[j].FileName })
	raw, err := json.Marshal(manifest)
	if err != nil || len(raw) > backupV2MaxManifestBytes {
		return manifest, nil, nil, nil, "", "", backupCounts{}, backupBoundError()
	}
	manifestPath := filepath.Join(dir, backupV2ManifestName)
	if _, err := writeBackupV2Artifact(manifestPath, raw); err != nil {
		return manifest, nil, nil, nil, "", "", backupCounts{}, err
	}
	if err := syncStoreDir(dir); err != nil {
		return manifest, nil, nil, nil, "", "", backupCounts{}, backupConflictError("a Palace backup set could not be synchronized")
	}
	counts := backupCounts{EdgesByClass: map[EdgeClass]int{}}
	structureRenders := make(map[string][]byte, len(snapshots))
	for database, snap := range snapshots {
		counts = addBackupCounts(counts, countSnapshot(snap))
		structureRenders[database] = canonicalRenderDatabase(database, snap)
	}
	return manifest, byDatabase, snapshots, rawFiles, backupV2Digest(raw), setStructureDigest(structureRenders), counts, nil
}
