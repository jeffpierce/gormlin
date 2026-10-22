package diag

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strconv"
	"time"
)

const PreviousLogReadLimit = 4 << 20

// SeedPrevious reads the newest bounded tail from path.1 followed by path,
// before the new file sink appends. It imports only WARN/ERROR JSON records.
func (r *Ring) SeedPrevious(path string, maxBytes int64) error {
	return r.SeedPreviousFormatBefore(path, maxBytes, "json", time.Time{})
}

// SeedPreviousFormatBefore imports bounded WARN/ERROR records from the active
// and first rotated file. A nonzero cutoff excludes records emitted during the
// current process, which lets boot reseed after loading persisted sink intent.
func (r *Ring) SeedPreviousFormatBefore(path string, maxBytes int64, format string, cutoff time.Time) error {
	if maxBytes <= 0 || maxBytes > PreviousLogReadLimit {
		maxBytes = PreviousLogReadLimit
	}
	if format != "json" && format != "text" {
		return errors.New("diag: previous log format must be text or json")
	}
	data, err := readPreviousTail(path, maxBytes)
	if err != nil {
		return err
	}
	rows := parsePreviousFormat(data, format)
	if !cutoff.IsZero() {
		kept := rows[:0]
		for _, row := range rows {
			if !row.Time.IsZero() && row.Time.Before(cutoff) {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.previousLost = 0
	if len(rows) > PreviousRingCapacity {
		r.previousLost = uint64(len(rows) - PreviousRingCapacity)
		rows = rows[len(rows)-PreviousRingCapacity:]
	}
	for i := range rows {
		rows[i].Seq = 0
		rows[i].PreviousSession = true
	}
	r.previous = rows
	return nil
}

func parsePreviousFormat(data []byte, _ string) []Entry {
	// A live format switch may leave both encodings in one rotated file.
	// Preserve their original order rather than dropping the earlier format.
	var rows []Entry
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), PreviousLogReadLimit)
	for scanner.Scan() {
		line := scanner.Bytes()
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			rows = append(rows, parsePrevious(line)...)
		} else {
			rows = append(rows, parsePreviousText(line)...)
		}
	}
	return rows
}

func parsePreviousText(data []byte) []Entry {
	rows := make([]Entry, 0, PreviousRingCapacity)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), PreviousLogReadLimit)
	for scanner.Scan() {
		fields, ok := parseTextFields(scanner.Text())
		if !ok || (fields["level"] != "WARN" && fields["level"] != "ERROR") {
			continue
		}
		when, err := time.Parse(time.RFC3339Nano, fields["time"])
		if err != nil {
			continue
		}
		attrs := make(map[string]string)
		for key, value := range fields {
			if key == "time" || key == "level" || key == "msg" || sensitiveKey(key) || bodyKey(key) {
				continue
			}
			if len(attrs) < MaxDiagnosticAttrs || priorityAttr(key) {
				attrs[key] = bound(value, MaxDiagnosticValue)
			}
		}
		if len(attrs) > MaxDiagnosticAttrs {
			for key := range attrs {
				if !priorityAttr(key) {
					delete(attrs, key)
					if len(attrs) <= MaxDiagnosticAttrs {
						break
					}
				}
			}
		}
		rows = append(rows, previousEntry(when, fields["level"], fields["msg"], attrs))
	}
	return rows
}

func parseTextFields(line string) (map[string]string, bool) {
	fields := make(map[string]string)
	for pos := 0; pos < len(line); {
		for pos < len(line) && line[pos] == ' ' {
			pos++
		}
		if pos == len(line) {
			break
		}
		start := pos
		for pos < len(line) && line[pos] != '=' && line[pos] != ' ' {
			pos++
		}
		if pos == start || pos >= len(line) || line[pos] != '=' {
			return nil, false
		}
		key := line[start:pos]
		pos++
		if pos < len(line) && line[pos] == '"' {
			valueStart := pos
			pos++
			escaped := false
			for pos < len(line) {
				if escaped {
					escaped = false
					pos++
					continue
				}
				if line[pos] == '\\' {
					escaped = true
					pos++
					continue
				}
				if line[pos] == '"' {
					pos++
					break
				}
				pos++
			}
			if pos > len(line) || line[pos-1] != '"' {
				return nil, false
			}
			value, err := strconv.Unquote(line[valueStart:pos])
			if err != nil {
				return nil, false
			}
			fields[key] = value
		} else {
			valueStart := pos
			for pos < len(line) && line[pos] != ' ' {
				pos++
			}
			fields[key] = line[valueStart:pos]
		}
	}
	return fields, true
}

func previousEntry(when time.Time, level, message string, attrs map[string]string) Entry {
	entry := Entry{Time: when, Level: level, Message: bound(message, MaxDiagnosticValue), Attrs: attrs, PreviousSession: true}
	entry.Module = attrs["module"]
	entry.OperationID = firstAttr(attrs, "operation_id", "op_id", "command_id")
	entry.TraceID = attrs["trace_id"]
	entry.ErrorType = firstAttr(attrs, "error_type", "cause_type")
	entry.Cause = firstAttr(attrs, "cause", "error", "reason")
	return entry
}

// readPreviousTail returns the newest maxBytes of path.1 followed by path, in
// write order. Missing files contribute nothing.
func readPreviousTail(path string, maxBytes int64) ([]byte, error) {
	active, err := readTail(path, maxBytes)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	remaining := maxBytes - int64(len(active))
	rotated := []byte(nil)
	if remaining > 0 {
		rotated, err = readTail(path+".1", remaining)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return append(append([]byte(nil), rotated...), active...), nil
}

func readTail(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := info.Size() - max
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		if newline := bytes.IndexByte(data, '\n'); newline >= 0 {
			data = data[newline+1:]
		} else {
			return nil, nil
		}
	}
	return data, nil
}

func parsePrevious(data []byte) []Entry {
	rows := make([]Entry, 0, PreviousRingCapacity)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), PreviousLogReadLimit)
	for scanner.Scan() {
		var raw map[string]json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &raw) != nil {
			continue
		}
		var level, message string
		_ = json.Unmarshal(raw["level"], &level)
		_ = json.Unmarshal(raw["msg"], &message)
		if level != "WARN" && level != "ERROR" {
			continue
		}
		var when time.Time
		_ = json.Unmarshal(raw["time"], &when)
		entry := Entry{Time: when, Level: level, Message: bound(message, MaxDiagnosticValue), Attrs: map[string]string{}, PreviousSession: true}
		for key, value := range raw {
			if key == "time" || key == "level" || key == "msg" || sensitiveKey(key) || bodyKey(key) {
				continue
			}
			var text string
			if json.Unmarshal(value, &text) != nil {
				continue
			}
			if len(entry.Attrs) < MaxDiagnosticAttrs || priorityAttr(key) {
				entry.Attrs[key] = bound(text, MaxDiagnosticValue)
			}
		}
		if len(entry.Attrs) > MaxDiagnosticAttrs {
			for key := range entry.Attrs {
				if !priorityAttr(key) {
					delete(entry.Attrs, key)
					if len(entry.Attrs) <= MaxDiagnosticAttrs {
						break
					}
				}
			}
		}
		entry.Module = entry.Attrs["module"]
		entry.OperationID = firstAttr(entry.Attrs, "operation_id", "op_id", "command_id")
		entry.TraceID = entry.Attrs["trace_id"]
		entry.ErrorType = firstAttr(entry.Attrs, "error_type", "cause_type")
		entry.Cause = firstAttr(entry.Attrs, "cause", "error", "reason")
		rows = append(rows, entry)
	}
	_ = scanner.Err()
	return rows
}

var _ slog.Handler = (*ringHandler)(nil)
