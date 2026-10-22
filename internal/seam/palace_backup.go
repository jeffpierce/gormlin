package seam

import "context"

// PalaceBackupService is the Palace backup, verify, restore and rehearsal
// surface (contracts/catalog/palace-backup.v1.md). The Store implements this
// directly at compile time: no second writer, no alternate copier, no SQLite
// mirror. No quarry file is a port of this file; the quarry has no receipt,
// no command identity and no idempotent replay for backup at all.
//
// Backup is per command (ruling 19): one call over the named databases
// produces one set and one durable receipt. Restore is rehearsal-only in v1
// (ruling 15): it reconstructs a verified set into an empty target directory
// and never writes over a live database's bytes. Rehearse backs up the named
// (current) databases and reconstructs that set twice, to prove the
// structure digest is stable across two independent reconstructions.
type PalaceBackupService interface {
	// Backup, Restore and Rehearse share one command envelope
	// (gormlin.palace.backup.mutate.v1) distinguished by Action; each action
	// accepts only its own fields, and a field that belongs to another
	// action is refused rather than ignored.
	Backup(ctx context.Context, in PalaceBackupMutation) (PalaceBackupReceipt, error)
	Restore(ctx context.Context, in PalaceBackupMutation) (PalaceBackupReceipt, error)
	Rehearse(ctx context.Context, in PalaceBackupMutation) (PalaceBackupReceipt, error)
	// ListBackups (gormlin.palace.backup.list.v1) reports each recorded set's
	// identity, named databases, artifacts, digests and last verify outcome.
	// It never implies a fresh verification.
	ListBackups(ctx context.Context, in PalaceBackupListQuery) (PalaceBackupListResult, error)
	// VerifyBackup (gormlin.palace.backup.verify.v1) re-runs the decode and
	// digest comparison against an existing set and writes nothing to either
	// path. Its result is an observation at read time, not a standing
	// guarantee.
	VerifyBackup(ctx context.Context, in PalaceBackupVerifyQuery) (PalaceBackupVerifyResult, error)
}

// PalaceBackupMutation is the one command envelope for backup, restore and
// rehearse. Field use by action:
//
//   - backup: CommandID, Databases (1-64, each catalogued), optional
//     ExpectedGeneration keyed by database. SetID and TargetDir are refused.
//   - restore: CommandID, SetID, TargetDir (absolute, outside the store
//     root, empty or nonexistent). Databases and ExpectedGeneration are
//     refused; the restored databases are exactly the named set's own.
//   - rehearse: CommandID, Databases (the *current* databases to back up),
//     TargetDir (absolute, outside the store root; the two reconstructions
//     land under TargetDir/run-1 and TargetDir/run-2, each created empty).
//     SetID and ExpectedGeneration are refused.
type PalaceBackupMutation struct {
	CommandID          string            `json:"command_id"`
	Action             string            `json:"action"`
	Databases          []string          `json:"databases,omitempty"`
	ExpectedGeneration map[string]string `json:"expected_generation,omitempty"`
	SetID              string            `json:"set_id,omitempty"`
	TargetDir          string            `json:"target_dir,omitempty"`
}

// PalaceBackupArtifact is one durable file a backup set carries: one per
// named database plus the catalog file.
type PalaceBackupArtifact struct {
	Database string `json:"database"`
	FileName string `json:"file_name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256,omitempty"`
}

// PalaceBackupDatabaseResult is what the receipt names for one database in
// the set: the stamped Generation it was copied at.
type PalaceBackupDatabaseResult struct {
	Database           string `json:"database"`
	GenerationSequence uint64 `json:"generation_sequence"`
	GenerationDigest   string `json:"generation_digest"`
	GraphRevision      uint64 `json:"graph_revision"`
	LineageID          string `json:"lineage_id,omitempty"`
	SnapshotSequence   uint64 `json:"snapshot_sequence,omitempty"`
	AppliedSequence    uint64 `json:"applied_sequence,omitempty"`
	WALBaseSequence    uint64 `json:"wal_base_sequence,omitempty"`
	WALHighestSequence uint64 `json:"wal_highest_sequence,omitempty"`
}

// PalaceBackupEdgeTriple identifies one differing edge row when a mismatch
// is localized. It never carries Metadata.
type PalaceBackupEdgeTriple struct {
	SourceID     int64  `json:"source_id"`
	TargetID     int64  `json:"target_id"`
	RelationType string `json:"relation_type"`
	Class        int    `json:"class"`
}

// PalaceBackupCounts is the count set the contract's verification compares.
// Vectors are counted separately from memories because a snapshot can
// round-trip every record while silently dropping embeddings.
type PalaceBackupCounts struct {
	Memories             int            `json:"memories"`
	VectorMemories       int            `json:"vector_memories"`
	EdgesByClass         map[string]int `json:"edges_by_class"`
	BrowserImports       int            `json:"browser_imports"`
	InstructionSnapshots int            `json:"instruction_snapshots"`
	MemoryReceipts       int            `json:"memory_receipts"`
	EmbeddingReceipts    int            `json:"embedding_receipts"`
	AutoEmbeds           int            `json:"auto_embeds"`
	GraphReceipts        int            `json:"graph_receipts"`
	IndexReceipts        int            `json:"index_receipts"`
	IndexRuns            int            `json:"index_runs"`
	MaintenanceReceipts  int            `json:"maintenance_receipts"`
	NextID               int64          `json:"next_id"`
	GraphRevision        uint64         `json:"graph_revision"`
}

// PalaceBackupReceipt is the one durable receipt a backup, restore or
// rehearse command produces. ByteDigest and StructureDigest are set-level:
// they span every artifact the command touched, framed in ascending name
// order. The pre-image set ID field named in the contract is not modeled
// here because v1 restore displaces nothing to have a pre-image of.
type PalaceBackupReceipt struct {
	FormatVersion   int                          `json:"format_version,omitempty"`
	ManifestDigest  string                       `json:"manifest_digest,omitempty"`
	CommandID       string                       `json:"command_id"`
	RequestDigest   string                       `json:"request_digest"`
	Action          string                       `json:"action"`
	SetID           string                       `json:"set_id"`
	Databases       []PalaceBackupDatabaseResult `json:"databases"`
	Artifacts       []PalaceBackupArtifact       `json:"artifacts"`
	ByteDigest      string                       `json:"byte_digest"`
	StructureDigest string                       `json:"structure_digest"`
	Counts          PalaceBackupCounts           `json:"counts"`
	VerifyOK        bool                         `json:"verify_ok"`
	VerifyCause     string                       `json:"verify_cause,omitempty"`
	MismatchKeys    []string                     `json:"mismatch_keys,omitempty"`
	FirstDiffMemory *int64                       `json:"first_differing_memory_id,omitempty"`
	FirstDiffEdge   *PalaceBackupEdgeTriple      `json:"first_differing_edge,omitempty"`
	TargetPath      string                       `json:"target_path,omitempty"`
	SavedAt         string                       `json:"saved_at"`
	Replayed        bool                         `json:"replayed"`
}

// PalaceBackupListQuery optionally narrows a list to sets that name one
// database; empty lists every recorded set.
type PalaceBackupListQuery struct {
	Database string `json:"database,omitempty"`
}

// PalaceBackupSetSummary is one row of a list reply. It never implies a
// fresh verification; LastVerifyAt/LastVerifyOK are whatever the most recent
// backup or verify command last observed.
type PalaceBackupSetSummary struct {
	FormatVersion   int                    `json:"format_version,omitempty"`
	ManifestDigest  string                 `json:"manifest_digest,omitempty"`
	SetID           string                 `json:"set_id"`
	CommandID       string                 `json:"command_id"`
	Databases       []string               `json:"databases"`
	Artifacts       []PalaceBackupArtifact `json:"artifacts"`
	ByteDigest      string                 `json:"byte_digest"`
	StructureDigest string                 `json:"structure_digest"`
	LastVerifyOK    bool                   `json:"last_verify_ok"`
	LastVerifyAt    string                 `json:"last_verify_at"`
	SavedAt         string                 `json:"saved_at"`
}

type PalaceBackupListResult struct {
	Sets []PalaceBackupSetSummary `json:"sets"`
}

// PalaceBackupVerifyQuery names one recorded set to re-verify. It writes
// nothing to either path.
type PalaceBackupVerifyQuery struct {
	SetID string `json:"set_id"`
}

type PalaceBackupVerifyResult struct {
	SetID           string                  `json:"set_id"`
	Databases       []string                `json:"databases"`
	ByteDigest      string                  `json:"byte_digest"`
	StructureDigest string                  `json:"structure_digest"`
	Counts          PalaceBackupCounts      `json:"counts"`
	OK              bool                    `json:"ok"`
	Cause           string                  `json:"cause,omitempty"`
	MismatchKeys    []string                `json:"mismatch_keys,omitempty"`
	FirstDiffMemory *int64                  `json:"first_differing_memory_id,omitempty"`
	FirstDiffEdge   *PalaceBackupEdgeTriple `json:"first_differing_edge,omitempty"`
	VerifiedAt      string                  `json:"verified_at"`
}
