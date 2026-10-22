package palace

// backup_ledger.go — the durable receipt ledger contracts/catalog/
// palace-backup.v1.md's "State ownership" section requires: deliberately
// **not** part of any backup set, so a receipt's own digest is never
// circular and a restore can never roll the ledger back.
//
// Ruling 16 is undecided (Jeff's). Its default — a sibling backups/
// directory rather than a new file beside the store's own — is implemented
// here behind backupLedgerPath, the one function every reader and writer
// calls, so the later ruling changes one function instead of every caller.
// W-native, not ported: the quarry has no receipt, no command identity and
// no idempotent replay for backup at all.

import (
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// backupLedgerMu serializes every ledger read-modify-write across every
// Store in this process. It is deliberately not a Store field: backup owns
// no field on the shared Store type (store.go is not this leaf's to edit),
// and one process-wide file-serialization mutex is a safe, simple v1 answer
// — it never blocks s.mu, so chat and mutation are never held up by it.
var backupLedgerMu sync.Mutex

// backupReceipt is the durable, gob-encoded record. Exported fields on an
// unexported type: encoding/gob ignores unexported fields even in a private
// type, the convention every other receipt family in this package uses.
type backupReceipt struct {
	CommandID, RequestDigest, Action, SetID string
	FormatVersion                           int
	ManifestDigest                          string
	Databases                               []backupDatabaseResult
	Artifacts                               []backupArtifactRecord
	ByteDigest, StructureDigest             string
	Counts                                  backupCounts
	VerifyOK                                bool
	VerifyCause                             string
	MismatchKeys                            []string
	FirstDiffMemoryID                       *int64
	FirstDiffEdge                           *PalaceBackupEdgeTripleLocal
	TargetPath                              string
	SavedAt                                 string
	// Writer is the receipt's key principal and replayed provenance. nil marks
	// a receipt stored before writer tracking (bare command_id key).
	Writer *seam.WriterStamp
}

func backupReceiptWriter(r backupReceipt) *seam.WriterStamp { return r.Writer }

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

// backupLedgerPath is pending ruling 16 (Jeff's); default is the sibling
// backups/ directory this contract already uses for set directories.
func (s *Store) backupLedgerPath() string {
	return filepath.Join(s.dir, "backups", "_gormlin-backup.gob")
}

func (s *Store) backupSetDir(setID string) string {
	return filepath.Join(s.dir, "backups", setID)
}

type backupLedgerFile struct {
	Receipts map[string]backupReceipt
}

func (s *Store) loadBackupLedger() (backupLedgerFile, error) {
	f, err := os.Open(s.backupLedgerPath())
	if errors.Is(err, os.ErrNotExist) {
		return backupLedgerFile{Receipts: map[string]backupReceipt{}}, nil
	}
	if err != nil {
		return backupLedgerFile{}, err
	}
	defer f.Close()
	var ledger backupLedgerFile
	if err := gob.NewDecoder(f).Decode(&ledger); err != nil {
		return backupLedgerFile{}, err
	}
	if ledger.Receipts == nil {
		ledger.Receipts = map[string]backupReceipt{}
	}
	return ledger, nil
}

func (s *Store) saveBackupLedger(ledger backupLedgerFile) error {
	path := s.backupLedgerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = gob.NewEncoder(f).Encode(ledger)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// backupLedgerLookup answers a replay check for the caller's own
// (principal, command_id) pair: found and identical-payload means replay;
// found and different means a conflicting command key. A pre-tracking receipt
// holding the same bare command_id is refused with the plain legacy message
// (a typed error), never replayed to this caller.
func (s *Store) backupLedgerLookup(commandID string, writer seam.WriterStamp) (backupReceipt, bool, error) {
	backupLedgerMu.Lock()
	defer backupLedgerMu.Unlock()
	ledger, err := s.loadBackupLedger()
	if err != nil {
		return backupReceipt{}, false, err
	}
	receipt, found := lookupReceipt(ledger.Receipts, writer, commandID, backupReceiptWriter)
	if found == receiptLegacy {
		return backupReceipt{}, false, s.legacyReceiptRefusal("backup", "", commandID, writer)
	}
	if found == receiptHit {
		s.writerDecision("backup_replay", "", commandID, writer, receipt.Writer)
	}
	return receipt, found == receiptHit, nil
}

// backupLedgerFindCommand reads a backup receipt by the command id an operator
// names (the repair gate's backup_receipt_id). It is a read of verified
// evidence, not a command: the caller's own receipt wins, otherwise the most
// recently saved receipt carrying that command id, whoever wrote it.
func (s *Store) backupLedgerFindCommand(commandID string, writer seam.WriterStamp) (backupReceipt, bool, error) {
	backupLedgerMu.Lock()
	defer backupLedgerMu.Unlock()
	ledger, err := s.loadBackupLedger()
	if err != nil {
		return backupReceipt{}, false, err
	}
	if receipt, found := lookupReceipt(ledger.Receipts, writer, commandID, backupReceiptWriter); found != receiptMiss {
		return receipt, true, nil
	}
	var best backupReceipt
	found := false
	for _, receipt := range ledger.Receipts {
		if receipt.CommandID == commandID && (!found || receipt.SavedAt > best.SavedAt) {
			best, found = receipt, true
		}
	}
	return best, found, nil
}

// backupLedgerFailure keeps a typed refusal (such as the legacy-receipt one)
// as itself and turns every other ledger failure into the unreadable error.
func backupLedgerFailure(err error) error {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return err
	}
	return backupUnreadableError("the Palace backup ledger is unreadable")
}

// backupLedgerRecord writes one receipt after its artifacts are in place. A
// second write under the same command ID with the identical RequestDigest is
// tolerated as an idempotent no-op (a concurrent replay of the same work);
// any other collision is the caller's ERR-COMMIT-CONFLICT to raise before
// calling this.
func (s *Store) backupLedgerRecord(receipt backupReceipt, writer seam.WriterStamp) error {
	backupLedgerMu.Lock()
	defer backupLedgerMu.Unlock()
	ledger, err := s.loadBackupLedger()
	if err != nil {
		return err
	}
	receipt.Writer = stampPtr(writer)
	key := receiptKeyFor(receipt.Writer, receipt.CommandID)
	if existing, ok := ledger.Receipts[key]; ok && existing.RequestDigest != receipt.RequestDigest {
		return errors.New("palace: backup command id conflicts with an existing receipt")
	}
	ledger.Receipts[key] = receipt
	s.writerDecision("backup_"+receipt.Action, "", receipt.CommandID, writer, nil)
	return s.saveBackupLedger(ledger)
}

// backupLedgerAll returns every recorded receipt, for list, in no particular
// order; the caller sorts.
func (s *Store) backupLedgerAll() ([]backupReceipt, error) {
	backupLedgerMu.Lock()
	defer backupLedgerMu.Unlock()
	ledger, err := s.loadBackupLedger()
	if err != nil {
		return nil, err
	}
	out := make([]backupReceipt, 0, len(ledger.Receipts))
	for _, receipt := range ledger.Receipts {
		out = append(out, receipt)
	}
	return out, nil
}

// backupLedgerBySetID finds the most recently saved receipt naming setID —
// restore and verify are addressed by set, not by the command that made it.
func (s *Store) backupLedgerBySetID(setID string) (backupReceipt, bool, error) {
	all, err := s.backupLedgerAll()
	if err != nil {
		return backupReceipt{}, false, err
	}
	var best backupReceipt
	found := false
	for _, receipt := range all {
		if receipt.SetID != setID {
			continue
		}
		if !found || receipt.SavedAt > best.SavedAt {
			best, found = receipt, true
		}
	}
	return best, found, nil
}

func backupNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }
