package conversation

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
)

// scanTranscriptLines streams the transcript at path (plain or compressed) one
// complete line at a time and keeps nothing: fn gets each line's bytes, valid
// only until it returns. It is for a reader that needs a few facts out of a
// file and would otherwise parse every message body into memory (and, for a
// parse kept open, hold it for the life of the process). An unterminated final
// line is the same error the strict whole-file read gives. A missing file is
// the error opening it gave, so callers keep testing errors.Is(err, os.ErrNotExist).
// It returns how many bytes it read.
func scanTranscriptLines(path, transcriptID string, fn func(lineNumber int, line []byte) error) (int64, error) {
	file, _, err := openTranscriptStream(path)
	if err != nil {
		return 0, fmt.Errorf("open conversation transcript %q: %w", transcriptID, err)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 256<<10)
	var line []byte
	var total int64
	for lineNumber := 1; ; lineNumber++ {
		line = line[:0]
		for {
			chunk, readErr := reader.ReadSlice('\n')
			line = append(line, chunk...)
			total += int64(len(chunk))
			if errors.Is(readErr, bufio.ErrBufferFull) {
				continue
			}
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return total, fmt.Errorf("read conversation transcript %q: %w", transcriptID, readErr)
			}
			if readErr != nil && len(line) > 0 { // EOF inside a line
				return total, fmt.Errorf("conversation transcript %q has an incomplete final line %d; read-only scan did not repair it: %w", transcriptID, lineNumber, io.ErrUnexpectedEOF)
			}
			break
		}
		if len(line) == 0 {
			return total, nil
		}
		if err := fn(lineNumber, bytes.TrimSuffix(line, []byte{'\n'})); err != nil {
			return total, err
		}
	}
}

// lineKind is the "kind" an encoded transcript line states in its envelope,
// read without decoding the line: the envelope is written before any body, so
// the key is in the first few hundred bytes. "" means it was not found there and
// the caller decodes the line.
func lineKind(line []byte) string {
	head := line
	if len(head) > 512 {
		head = head[:512]
	}
	const key = `"kind":"`
	at := bytes.Index(head, []byte(key))
	if at < 0 {
		return ""
	}
	rest := head[at+len(key):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return string(rest[:end])
}
