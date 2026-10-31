package palace

// backup_types.go — the facts one backup set carries. A set's own directory
// (manifest.json and its artifacts) is the only authority for them: nothing
// else is written beside the set, and backup_set_facts.go derives these
// values from the directory on every read.

import "path/filepath"

const backupDirName = "backups"

// backupReceipt is what a backup action reports and what a set's directory
// yields when read; backup_wire.go turns it into the seam shapes.
type backupReceipt struct {
	CommandID, Action, SetID    string
	FormatVersion               int
	ManifestDigest              string
	Databases                   []backupDatabaseResult
	Artifacts                   []backupArtifactRecord
	ByteDigest, StructureDigest string
	Counts                      backupCounts
	VerifyOK                    bool
	VerifyCause                 string
	MismatchKeys                []string
	FirstDiffMemoryID           *int64
	FirstDiffEdge               *PalaceBackupEdgeTripleLocal
	TargetPath                  string
	SavedAt                     string
}

type backupDatabaseResult struct {
	Database                            string
	GraphRevision                       uint64
	GenerationDigest                    string
	LineageID                           string
	SnapshotSequence, AppliedSequence   uint64
	WALBaseSequence, WALHighestSequence uint64
}

type backupArtifactRecord struct {
	Database, FileName string
	Bytes              int64
	SHA256             string
}

func (s *Store) backupSetDir(setID string) string {
	return filepath.Join(s.dir, backupDirName, setID)
}
