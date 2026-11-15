package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoverActionTail completes only a writer-produced record proven by the
// retained action index, preceding preparation and atomic job-file anchor.
// It appends missing bytes; no existing byte or cursor position is changed.
// An opaque or conflicting tail remains untouched and is reported to callers.
// The caller holds both s.mu and the jobfiles placement lock.
func (s *Store) recoverActionTail(dir string, b body) error {
	name, err := actionHistoryName(dir)
	if err != nil {
		return s.recoverActionPointer(dir, b, err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) && b.ActionAnchor == nil && name == defaultActionHistory {
		return nil
	}
	if err != nil {
		return s.switchUnreadableActionHistory(dir, b, name, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	end := info.Size()
	var last [1]byte
	if _, err = f.ReadAt(last[:], end-1); err != nil || last[0] == '\n' {
		return err
	}
	start, err := actionLineStart(f, end)
	if err != nil {
		return err
	}
	tail := make([]byte, end-start)
	if _, err = f.ReadAt(tail, start); err != nil {
		return err
	}
	previous, err := previousActionRecord(f, start, b.Record.JobTarget)
	if err != nil {
		return err
	}
	record, complete, err := provenTailRecord(dir, b, previous, tail)
	if err != nil {
		// The suffix is genuinely unknown. Keep a durable copy before
		// replacing the active file with its exact valid prefix.
		if closeErr := f.Close(); closeErr != nil {
			return closeErr
		}
		return s.preserveUnknownActionTail(dir, name, b, start, err)
	}
	encoded, err := json.Marshal(record)
	if err != nil || !bytes.HasPrefix(encoded, tail) {
		if closeErr := f.Close(); closeErr != nil {
			return closeErr
		}
		return s.preserveUnknownActionTail(dir, name, b, start, fmt.Errorf("tail differs from retained identity"))
	}
	if !complete && !tailHasIdentity(tail, record.Action.Receipt) {
		if closeErr := f.Close(); closeErr != nil {
			return closeErr
		}
		return s.preserveUnknownActionTail(dir, name, b, start, fmt.Errorf("tail lacks complete command and receipt identities"))
	}
	// Append after the existing suffix; failure leaves all previous bytes intact.
	missing := append(append([]byte(nil), encoded[len(tail):]...), '\n')
	if _, err = f.WriteAt(missing, end); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	s.actionMutationLog(slog.LevelWarn, "job action journal tail reconciled", "module", "jobs", "receipt", true,
		"job_id", b.Record.JobID, "command_id", record.Action.Receipt.CommandID,
		"phase", record.Phase, "retained_tail_bytes", len(tail), "appended_bytes", len(missing),
		"effect", "original bytes and action identity retained")
	return nil
}

// actionLineStart returns the byte after the preceding newline, scanning at
// most one bounded record backwards. end includes the unterminated record.
func actionLineStart(f *os.File, end int64) (int64, error) {
	buf := make([]byte, 4096)
	pos := end
	for pos > 0 {
		n := int64(len(buf))
		if n > pos {
			n = pos
		}
		pos -= n
		if _, err := f.ReadAt(buf[:n], pos); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			start := pos + int64(i) + 1
			if end-start > filestore.MaxLineBytes {
				return 0, fmt.Errorf("action journal record exceeds its line bound")
			}
			return start, nil
		}
		if end-pos > filestore.MaxLineBytes {
			return 0, fmt.Errorf("action journal record exceeds its line bound")
		}
	}
	return 0, nil
}

func previousActionRecord(f *os.File, start int64, target seam.JobTarget) (actionJournalRecord, error) {
	if start == 0 {
		return actionJournalRecord{}, nil
	}
	// The prefix ends in a newline. Locate only its final bounded record.
	pos, err := actionLineStart(f, start-1)
	if err != nil {
		return actionJournalRecord{}, err
	}
	var previous actionJournalRecord
	err = scanActionReader(io.NewSectionReader(f, pos, start-pos), target, func(_ int64, row actionJournalRecord) error {
		previous = row
		return nil
	})
	return previous, err
}

func provenTailRecord(dir string, b body, previous actionJournalRecord, tail []byte) (actionJournalRecord, bool, error) {
	var row actionJournalRecord
	if json.Unmarshal(tail, &row) == nil {
		if err := verifyTailRecord(dir, b, previous, row); err != nil {
			return row, true, err
		}
		return row, true, nil
	}
	if previous.Phase == "prepared" {
		phase := "aborted"
		if b.ActionAnchor != nil && reflect.DeepEqual(*b.ActionAnchor, previous.Action) {
			phase = "committed"
		}
		row = actionJournalRecord{Phase: phase, Action: previous.Action}
		if err := verifyTailRecord(dir, b, previous, row); err != nil {
			return row, false, err
		}
		return row, false, nil
	}
	row, err := findPreparedTail(dir, b.Record.JobTarget, tail)
	if err != nil {
		return row, false, err
	}
	return row, false, verifyTailRecord(dir, b, previous, row)
}

func verifyTailRecord(dir string, b body, previous, row actionJournalRecord) error {
	if row.Action.Receipt.JobTarget != b.Record.JobTarget || row.Action.Receipt.CommandID == "" || row.Action.Receipt.ReceiptID == "" || !validActionJournalPhase(row.Phase) || !validActionState(row.Action.State) {
		return fmt.Errorf("action journal incomplete tail has invalid identity")
	}
	indexed, found, err := readActionIndex(dir, b.Record.JobTarget, row.Action.Receipt.CommandID)
	if err != nil || !found {
		return fmt.Errorf("action journal incomplete tail lacks its exact index: %w", err)
	}
	switch row.Phase {
	case "prepared":
		if previous.Phase == "prepared" || !reflect.DeepEqual(indexed, row) {
			return fmt.Errorf("action preparation does not match retained index")
		}
	case "committed", "aborted":
		anchored := b.ActionAnchor != nil && reflect.DeepEqual(*b.ActionAnchor, row.Action)
		if previous.Phase != "prepared" || !reflect.DeepEqual(previous.Action, row.Action) || (row.Phase == "committed") != anchored || !reflect.DeepEqual(indexed.Action, row.Action) {
			return fmt.Errorf("action settlement differs from preparation or anchor")
		}
	case "progress":
		if previous.Phase == "prepared" || (indexed.Phase != "committed" && indexed.Phase != "progress") || !reflect.DeepEqual(indexed.Action.Receipt, row.Action.Receipt) || !actionTransition(indexed.Action.State, row.Action.State) {
			return fmt.Errorf("action progress differs from retained admission")
		}
	}
	return nil
}

// A partial line must itself contain both identities, rather than relying on
// a common prefix like '{' and guessing which prepared record it represents.
func tailHasIdentity(tail []byte, receipt seam.JobActionReceipt) bool {
	command, _ := json.Marshal(receipt.CommandID)
	id, _ := json.Marshal(receipt.ReceiptID)
	return bytes.Contains(tail, append([]byte(`"command_id":`), command...)) && bytes.Contains(tail, append([]byte(`"receipt_id":`), id...))
}

func findPreparedTail(dir string, target seam.JobTarget, tail []byte) (actionJournalRecord, error) {
	indexes, err := os.Open(filepath.Join(dir, "by-command"))
	if err != nil {
		return actionJournalRecord{}, err
	}
	defer indexes.Close()
	var candidate actionJournalRecord
	found := false
	for {
		entries, readErr := indexes.ReadDir(64)
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, "by-command", entry.Name()))
			var row actionJournalRecord
			if err != nil || len(raw) > filestore.MaxLineBytes || json.Unmarshal(raw, &row) != nil || row.Phase != "prepared" || row.Action.Receipt.JobTarget != target {
				continue
			}
			indexed, ok, err := readActionIndex(dir, target, row.Action.Receipt.CommandID)
			encoded, marshalErr := json.Marshal(row)
			if err != nil || !ok || !reflect.DeepEqual(indexed, row) || marshalErr != nil || !bytes.HasPrefix(encoded, tail) || !tailHasIdentity(tail, row.Action.Receipt) {
				continue
			}
			if found {
				return actionJournalRecord{}, fmt.Errorf("action journal incomplete tail matches multiple identities")
			}
			candidate, found = row, true
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return actionJournalRecord{}, readErr
		}
	}
	if !found {
		return actionJournalRecord{}, fmt.Errorf("action journal incomplete tail has no proven identity")
	}
	return candidate, nil
}
