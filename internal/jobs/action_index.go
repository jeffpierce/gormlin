package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func actionIndexPath(dir string, command seam.OpaqueID) string {
	hash := sha256.Sum256([]byte(command))
	return filepath.Join(dir, "by-command", hex.EncodeToString(hash[:])+".json")
}

func actionRecoveredIndexPath(dir string, command seam.OpaqueID) string {
	return filepath.Join(dir, "recovered-by-command", filepath.Base(actionIndexPath(dir, command)))
}

func readActionIndex(dir string, target seam.JobTarget, command seam.OpaqueID) (actionJournalRecord, bool, error) {
	f, err := os.Open(actionRecoveredIndexPath(dir, command))
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.Open(actionIndexPath(dir, command))
	}
	if errors.Is(err, os.ErrNotExist) {
		return actionJournalRecord{}, false, nil
	}
	if err != nil {
		return actionJournalRecord{}, false, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, filestore.MaxLineBytes+1))
	if err != nil {
		return actionJournalRecord{}, false, err
	}
	if len(raw) > filestore.MaxLineBytes {
		return actionJournalRecord{}, false, fmt.Errorf("action index record exceeds its bound")
	}
	var record actionJournalRecord
	if json.Unmarshal(raw, &record) != nil || record.Action.Receipt.JobTarget != target || record.Action.Receipt.CommandID != command || record.Action.Receipt.ReceiptID == "" {
		return actionJournalRecord{}, false, fmt.Errorf("action index identity is invalid")
	}
	if !validActionJournalPhase(record.Phase) {
		return actionJournalRecord{}, false, fmt.Errorf("action index phase is invalid")
	}
	return record, true, nil
}

// Each command has one independently replaceable lookup record. The job's
// journal remains the paging authority; the index is reconciled with its last
// append before another mutation is allowed.
func writeActionIndex(dir string, record actionJournalRecord) error {
	path := actionIndexPath(dir, record.Action.Receipt.CommandID)
	recovered := actionRecoveredIndexPath(dir, record.Action.Receipt.CommandID)
	if _, err := os.Stat(recovered); err == nil {
		path = recovered
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeActionIndexAt(path, record)
}

func writeActionIndexAt(path string, record actionJournalRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".action-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	syncActionDir(filepath.Dir(path))
	return nil
}

func lastActionRecord(dir string, target seam.JobTarget, required bool) (actionJournalRecord, error) {
	name, err := actionHistoryName(dir)
	if err != nil {
		return actionJournalRecord{}, err
	}
	f, err := os.Open(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) && !required {
		return actionJournalRecord{}, nil
	}
	if err != nil {
		return actionJournalRecord{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return actionJournalRecord{}, err
	}
	if info.Size() == 0 {
		if required {
			return actionJournalRecord{}, fmt.Errorf("action journal is unexpectedly empty")
		}
		return actionJournalRecord{}, nil
	}
	size := info.Size()
	var end [1]byte
	if _, err = f.ReadAt(end[:], size-1); err != nil || end[0] != '\n' {
		return actionJournalRecord{}, fmt.Errorf("action journal has an incomplete final record")
	}
	start := size - 1
	buf := make([]byte, 4096)
	for start > 0 && size-start <= filestore.MaxLineBytes+1 {
		n := int64(len(buf))
		if n > start {
			n = start
		}
		start -= n
		if _, err = f.ReadAt(buf[:n], start); err != nil && !errors.Is(err, io.EOF) {
			return actionJournalRecord{}, err
		}
		for i := int(n) - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				start += int64(i) + 1
				goto found
			}
		}
	}
found:
	if size-start > filestore.MaxLineBytes+1 {
		return actionJournalRecord{}, fmt.Errorf("action journal record exceeds its bound")
	}
	raw := make([]byte, size-start)
	if _, err = f.ReadAt(raw, start); err != nil {
		return actionJournalRecord{}, err
	}
	var record actionJournalRecord
	if json.Unmarshal(raw, &record) != nil || record.Action.Receipt.JobTarget != target || record.Action.Receipt.CommandID == "" || record.Action.Receipt.ReceiptID == "" {
		return actionJournalRecord{}, fmt.Errorf("last action journal record is invalid")
	}
	if !validActionJournalPhase(record.Phase) {
		return actionJournalRecord{}, fmt.Errorf("last action journal phase is invalid")
	}
	return record, nil
}

func validActionJournalPhase(phase string) bool {
	return phase == "prepared" || phase == "committed" || phase == "aborted" || phase == "progress"
}
