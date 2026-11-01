package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FindOperationOutcome reads the retained terminal outcome of one operation
// from the transcript files, whichever conversation it ran in. The terminal
// result line is the authority; an assistant message that carries the
// operation id and an outcome is the fallback. The time is when the line was
// written. Nothing is cached: the files are the book.
func (f *TranscriptFiles) FindOperationOutcome(ctx context.Context, operationID string) (outcome string, at time.Time, found bool, err error) {
	if operationID == "" {
		return "", time.Time{}, false, nil
	}
	paths, err := filepath.Glob(filepath.Join(f.root, "gen-*.jsonl"))
	if err != nil {
		return "", time.Time{}, false, err
	}
	needle := []byte(operationID)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return "", time.Time{}, false, err
		}
		o, t, ok, err := scanFileForOutcome(path, needle, operationID)
		if err != nil {
			return "", time.Time{}, false, err
		}
		if ok {
			return o, t, true, nil
		}
	}
	return "", time.Time{}, false, nil
}

func scanFileForOutcome(path string, needle []byte, operationID string) (string, time.Time, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", time.Time{}, false, nil
		}
		return "", time.Time{}, false, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	var fallback string
	var fallbackAt time.Time
	for {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 && raw[len(raw)-1] == '\n' && bytes.Contains(raw, needle) {
			var line transcriptFileLine
			if json.Unmarshal(bytes.TrimSuffix(raw, []byte{'\n'}), &line) == nil && line.OperationID == operationID {
				if line.Kind == "result" {
					var r struct {
						Outcome string `json:"outcome"`
					}
					if json.Unmarshal(line.Result, &r) == nil && r.Outcome != "" {
						return r.Outcome, line.At, true, nil
					}
				}
				if line.Message != nil && line.Message.Outcome != "" && strings.EqualFold(line.Message.Role, "assistant") {
					fallback, fallbackAt = string(line.Message.Outcome), line.At
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return "", time.Time{}, false, readErr
		}
	}
	return fallback, fallbackAt, fallback != "", nil
}
