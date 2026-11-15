package jobs

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A prepared admission becomes effective only when the same action is the
// job body's anchor. Commit/abort records make this decision durable without
// growing the job file with history. Progress changes never change the anchor.
type actionJournalRecord struct {
	Phase  string         `json:"phase"`
	Action seam.JobAction `json:"action"`
}

func (s *Store) withActions(target seam.JobTarget, fn func(string) error) error {
	return s.jobs.WithSidecarPath(string(target.JobID), jobfiles.CommandActionsExt, fn)
}

func appendActionRecord(path string, record actionJournalRecord) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	name, err := actionHistoryName(path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(path, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err = f.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			return fmt.Errorf("action journal has an incomplete final record")
		}
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(raw) > filestore.MaxLineBytes {
		return fmt.Errorf("action journal record exceeds its line bound")
	}
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err = f.Write(append(raw, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// scanActionJournal visits records in append order with byte offsets. It
// rejects torn or malformed evidence and never loads the full history.
func scanActionJournal(path string, target seam.JobTarget, required bool, visit func(int64, actionJournalRecord) error) error {
	name, err := actionHistoryName(path)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(path, name))
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return scanActionReader(f, target, visit)
}

func scanActionReader(source io.Reader, target seam.JobTarget, visit func(int64, actionJournalRecord) error) error {
	r := bufio.NewReaderSize(source, 64<<10)
	var offset int64
	for {
		var line []byte
		for {
			part, e := r.ReadSlice('\n')
			line = append(line, part...)
			if len(line) > filestore.MaxLineBytes+1 {
				return fmt.Errorf("action journal record exceeds its line bound")
			}
			if errors.Is(e, bufio.ErrBufferFull) {
				continue
			}
			if errors.Is(e, io.EOF) && len(line) == 0 {
				return nil
			}
			if e != nil {
				return fmt.Errorf("action journal has an incomplete final record: %w", e)
			}
			break
		}
		var row actionJournalRecord
		if err := json.Unmarshal(line, &row); err != nil || row.Action.Receipt.JobTarget != target || row.Action.Receipt.CommandID == "" || row.Action.Receipt.ReceiptID == "" {
			return fmt.Errorf("action journal contains an invalid record at byte %d", offset)
		}
		switch row.Phase {
		case "prepared", "committed", "aborted", "progress":
		default:
			return fmt.Errorf("action journal has an unknown phase at byte %d", offset)
		}
		if err := visit(offset, row); err != nil {
			return err
		}
		offset += int64(len(line))
	}
}

func (s *Store) appendAction(target seam.JobTarget, phase string, action seam.JobAction) error {
	err := s.withActions(target, func(path string) error {
		record := actionJournalRecord{Phase: phase, Action: action}
		if phase == "prepared" {
			if err := writeActionIndex(path, record); err != nil {
				return err
			}
		}
		if err := appendActionRecord(path, record); err != nil {
			return err
		}
		if phase != "prepared" {
			return writeActionIndex(path, record)
		}
		return nil
	})
	return storeErr("write action journal", err)
}
