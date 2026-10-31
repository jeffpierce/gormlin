package palace

// backup_record.go — the record a finished backup or rehearsal leaves beside
// its set: backups/<set id>.json, written once with internal/filestore. The set
// directory itself stays a pure copy of the data (manifest and artifacts only),
// so the record sits next to it, not inside it. List, verify and restore find a
// set by its record; the maintenance repair gate reads the same record to see
// that a set covers the Generation it is about to change.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// backupMaxRecords bounds how many set records one list reads. Reaching it is a
// refusal that names the bound, never a silently shorter list.
const backupMaxRecords = 1024

// backupReceipt is what a backup action reports and what the set's record
// holds; backup_wire.go turns it into the seam shapes.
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
	GenerationSequence, GraphRevision   uint64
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

func (s *Store) backupFiles() (*filestore.Store, error) {
	return filestore.New(s.dir, s.log)
}

const backupDirName = "backups"

func backupRecordName(setID string) string { return backupDirName + "/" + setID + ".json" }

// backupRecordSave writes the record of a set whose artifacts are already in
// place.
func (s *Store) backupRecordSave(receipt backupReceipt, writer seam.WriterStamp) error {
	files, err := s.backupFiles()
	if err != nil {
		return err
	}
	if err := files.WriteJSON(backupRecordName(receipt.SetID), receipt); err != nil {
		return err
	}
	s.writerDecision("backup_"+receipt.Action, "", receipt.CommandID, writer)
	return nil
}

// backupRecordBySetID reads the record of one set; found is false when no
// record names it.
func (s *Store) backupRecordBySetID(setID string) (receipt backupReceipt, found bool, err error) {
	if setID == "" || filepath.Base(setID) != setID {
		return backupReceipt{}, false, nil
	}
	files, err := s.backupFiles()
	if err != nil {
		return backupReceipt{}, false, err
	}
	err = files.ReadJSON(backupRecordName(setID), &receipt)
	if errors.Is(err, os.ErrNotExist) {
		return backupReceipt{}, false, nil
	}
	if err != nil {
		return backupReceipt{}, false, err
	}
	return receipt, true, nil
}

// backupRecordAll reads every set record, newest first.
func (s *Store) backupRecordAll() ([]backupReceipt, error) {
	files, err := s.backupFiles()
	if err != nil {
		return nil, err
	}
	names, err := files.List(backupDirName, ".json")
	if err != nil {
		return nil, err
	}
	if len(names) > backupMaxRecords {
		return nil, fmt.Errorf("palace: %d backup records exceed the %d-record bound", len(names), backupMaxRecords)
	}
	out := make([]backupReceipt, 0, len(names))
	for _, name := range names {
		var receipt backupReceipt
		if err := files.ReadJSON(backupDirName+"/"+name, &receipt); err != nil {
			return nil, err
		}
		out = append(out, receipt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SavedAt > out[j].SavedAt })
	return out, nil
}

// backupRecordByCommand finds the newest record made under a command id; the
// repair gate accepts a command id as well as a set id.
func (s *Store) backupRecordByCommand(commandID string) (backupReceipt, bool, error) {
	all, err := s.backupRecordAll()
	if err != nil {
		return backupReceipt{}, false, err
	}
	for _, receipt := range all {
		if receipt.CommandID == commandID {
			return receipt, true, nil
		}
	}
	return backupReceipt{}, false, nil
}

func backupNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }
