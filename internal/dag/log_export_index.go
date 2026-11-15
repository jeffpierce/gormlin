package dag

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrLogExportTailIncomplete preserves an uncertain receipt for recovery.
var ErrLogExportTailIncomplete = errors.New("the final transition-log export index record is incomplete")

// The index is an append-only job sidecar. The jobfiles placement lock keeps
// reads and appends ordered with archive, unarchive, and deletion.
func (s *Store) withLogExportIndex(run seam.OpaqueID, fn func(string) error) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	return jobs.WithSidecarPath(string(run), jobfiles.DAGLogExportsExt, fn)
}

func ensureLogExportIndex(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	err = f.Sync()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// appendLogExport refuses a torn tail instead of silently truncating evidence.
// A complete line left by an uncertain write can be found by command replay.
func appendLogExport(path string, receipt seam.DAGLogExportReceipt) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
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
			return ErrLogExportTailIncomplete
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	if len(raw) > filestore.MaxLineBytes {
		return fmt.Errorf("log export index record exceeds the line bound")
	}
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err = f.Write(append(raw, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// readLogExportPage uses a byte cursor, so the index is never loaded whole.
// A partial or malformed record is an error, never an apparently complete page.
func readLogExportPage(path string, run seam.OpaqueID, offset, cutoff int64, limit int, required bool) ([]seam.DAGLogExportReceipt, int64, bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		if offset != 0 {
			return nil, 0, false, fmt.Errorf("log export cursor is outside the index")
		}
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, false, err
	}
	end := info.Size()
	if cutoff >= 0 {
		if cutoff > end {
			return nil, 0, false, fmt.Errorf("log export index was shortened during observation")
		}
		end = cutoff
	}
	if offset < 0 || offset > end {
		return nil, 0, false, fmt.Errorf("log export cursor is outside the index")
	}
	if offset > 0 {
		var previous [1]byte
		if _, err = f.ReadAt(previous[:], offset-1); err != nil || previous[0] != '\n' {
			return nil, 0, false, fmt.Errorf("log export cursor is not a record boundary")
		}
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return nil, 0, false, err
	}
	reader := bufio.NewReaderSize(io.LimitReader(f, end-offset), 64<<10)
	rows := make([]seam.DAGLogExportReceipt, 0, limit)
	next := offset
	for len(rows) < limit {
		line, readErr := readLogExportLine(reader)
		if errors.Is(readErr, io.EOF) && len(line) == 0 {
			return rows, next, false, nil
		}
		if readErr != nil {
			return rows, next, false, readErr
		}
		var receipt seam.DAGLogExportReceipt
		if err = json.Unmarshal(line, &receipt); err != nil || receipt.RunID != run || receipt.CommandID == "" || receipt.ReceiptID == "" || receipt.Digest == "" {
			return rows, next, false, fmt.Errorf("log export index contains an invalid record")
		}
		rows = append(rows, receipt)
		next += int64(len(line)) + 1
	}
	_, err = reader.Peek(1)
	if errors.Is(err, io.EOF) {
		return rows, next, false, nil
	}
	if err != nil {
		return rows, next, false, err
	}
	return rows, next, true, nil
}

// logExportIndexEnd freezes the byte boundary before a catalog read. The page
// reader reports any torn tail after retaining the earlier verified records.
func logExportIndexEnd(path string, required bool) (int64, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// readLatestLogExport reads only the final bounded record for the run header.
func readLatestLogExport(path string, run seam.OpaqueID, required bool) (*seam.DAGLogExportReceipt, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil, err
	}
	var last [1]byte
	if _, err = f.ReadAt(last[:], info.Size()-1); err != nil {
		return nil, err
	}
	if last[0] != '\n' {
		return nil, ErrLogExportTailIncomplete
	}
	end, start := info.Size()-1, info.Size()-1
	for start > 0 && info.Size()-1-start <= filestore.MaxLineBytes {
		start -= 4096
		if start < 0 {
			start = 0
		}
		part := make([]byte, end-start)
		if _, err = f.ReadAt(part, start); err != nil {
			return nil, err
		}
		for i := len(part) - 1; i >= 0; i-- {
			if part[i] == '\n' {
				start += int64(i + 1)
				goto found
			}
		}
		end = start
	}
found:
	if info.Size()-1-start > filestore.MaxLineBytes {
		return nil, fmt.Errorf("log export index record exceeds the line bound")
	}
	buf := make([]byte, info.Size()-1-start)
	if _, err = f.ReadAt(buf, start); err != nil {
		return nil, err
	}
	var receipt seam.DAGLogExportReceipt
	if err = json.Unmarshal(buf, &receipt); err != nil || receipt.RunID != run || receipt.CommandID == "" || receipt.ReceiptID == "" || receipt.Digest == "" {
		return nil, fmt.Errorf("log export index contains an invalid final record")
	}
	return &receipt, nil
}

// recoverLogExportTail repairs only a complete, valid JSON receipt whose
// terminating newline was interrupted. A partial record is never truncated:
// its command or receipt may have been acknowledged before damage occurred.
func recoverLogExportTail(path string, run seam.OpaqueID, required bool, verify func(seam.DAGLogExportReceipt) error) (*seam.DAGLogExportReceipt, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil, err
	}
	var last [1]byte
	if _, err = f.ReadAt(last[:], info.Size()-1); err != nil {
		return nil, err
	}
	if last[0] == '\n' {
		return nil, nil
	}
	start := info.Size() - int64(filestore.MaxLineBytes) - 1
	if start < 0 {
		start = 0
	}
	tail := make([]byte, info.Size()-start)
	if _, err = f.ReadAt(tail, start); err != nil {
		return nil, err
	}
	at := bytes.LastIndexByte(tail, '\n')
	if at < 0 && start != 0 {
		return nil, ErrLogExportTailIncomplete
	}
	var receipt seam.DAGLogExportReceipt
	if err = json.Unmarshal(tail[at+1:], &receipt); err != nil || receipt.SchemaVersion != seam.DAGLogExportedSchema || receipt.RunID != run || receipt.CommandID == "" || receipt.ReceiptID == "" || receipt.Digest == "" || receipt.MediaType == "" || receipt.Path == "" || receipt.CreatedAt.IsZero() {
		return nil, ErrLogExportTailIncomplete
	}
	if err = verify(receipt); err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return nil, err
	}
	if _, err = f.Write([]byte{'\n'}); err != nil {
		return nil, err
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	return &receipt, nil
}

func readLogExportLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > filestore.MaxLineBytes+1 {
			return nil, fmt.Errorf("log export index record exceeds the line bound")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return nil, ErrLogExportTailIncomplete
		}
		if err != nil {
			return nil, err
		}
		return line[:len(line)-1], nil
	}
}
