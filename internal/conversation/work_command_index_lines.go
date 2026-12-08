package conversation

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexTranscript adds the ids of one transcript, plain or compressed.
func (x *workCommandIndex) indexTranscript(conversation, path string) (read int64, compressed bool, err error) {
	stream, compressed, err := openTranscriptStream(path)
	if err != nil {
		return 0, compressed, err
	}
	defer func() { err = errors.Join(err, stream.Close()) }()
	read, err = scanWorkCommandLines(stream, func(key indexKey) { x.add(key, conversation, true) })
	return read, compressed, err
}

// scanWorkCommandLines calls found with the command id of every admission line
// and work decision fact in r, and the operation id of every result line. A
// line is decided from its first buffer: one that is none of these is skipped
// without being kept (message lines can be megabytes long), and a result
// line's operation id is read from there without its result.
func scanWorkCommandLines(r io.Reader, found func(indexKey)) (read int64, err error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var line []byte
	inLine, keep := false, false
	for {
		chunk, readErr := br.ReadSlice('\n')
		read += int64(len(chunk))
		if len(chunk) > 0 {
			if !inLine {
				inLine, line = true, line[:0]
				var operation seam.OpaqueID
				keep, operation = workCommandLineWanted(chunk, readErr == nil)
				if operation != "" {
					found(indexKey{operation: true, id: operation})
				}
			}
			if keep {
				line = append(line, chunk...)
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if inLine && keep {
			if lineErr := indexWorkCommandLine(line, found); lineErr != nil {
				return read, lineErr
			}
		}
		inLine = false
		if errors.Is(readErr, io.EOF) {
			return read, nil
		}
		if readErr != nil {
			return read, readErr
		}
	}
}

var (
	kindField      = []byte(`"kind":"`)
	admissionTag   = []byte(`admission"`)
	factTag        = []byte(factKinds + `"`)
	resultTag      = []byte(`result"`)
	decisionName   = []byte(`"` + workDecisionFact + `"`)
	operationField = []byte(`"operation_id":"`)
	atField        = []byte(`"at":"`)
)

// workCommandLineWanted decides from the start of a line whether it can be an
// admission line, a work decision fact or a result line. json.Marshal writes
// transcriptFileLine's fields in order, "kind" third and "operation_id" (when
// set) before "at", every field before "at" a scalar, and escapes every quote
// inside a string, so the first "kind":" and "at":" in the bytes are the
// line's own, and an "operation_id":" before that "at" is too. A line it
// cannot decide from its head is kept and parsed, never guessed. operation is
// the id of a result line read from its head.
func workCommandLineWanted(head []byte, whole bool) (keep bool, operation seam.OpaqueID) {
	at := bytes.Index(head, kindField)
	if at < 0 {
		return len(bytes.TrimSpace(head)) > 0, ""
	}
	kind := head[at+len(kindField):]
	switch {
	case bytes.HasPrefix(kind, admissionTag):
		return true, ""
	case bytes.HasPrefix(kind, factTag):
		return !whole || bytes.Contains(head, decisionName), ""
	case bytes.HasPrefix(kind, resultTag):
		timeAt := bytes.Index(head, atField)
		if timeAt < 0 {
			return true, ""
		}
		opAt := bytes.Index(head[:timeAt], operationField)
		if opAt < 0 {
			return false, "" // no operation id: FindOperationOutcome never matches it
		}
		value := head[opAt+len(operationField) : timeAt]
		end := bytes.IndexByte(value, '"')
		if end <= 0 || bytes.IndexByte(value[:end], '\\') >= 0 {
			return true, ""
		}
		return false, seam.OpaqueID(value[:end])
	}
	return false, ""
}

func indexWorkCommandLine(line []byte, found func(indexKey)) error {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	var top struct {
		Kind        string          `json:"kind"`
		OperationID string          `json:"operation_id"`
		Fact        string          `json:"fact"`
		Accepted    json.RawMessage `json:"accepted"`
		Value       json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(line, &top); err != nil {
		return fmt.Errorf("a transcript line is not whole JSON: %w", err)
	}
	var command seam.OpaqueID
	var err error
	switch {
	case top.Kind == "result":
		if top.OperationID != "" {
			found(indexKey{operation: true, id: seam.OpaqueID(top.OperationID)})
		}
		return nil
	case top.Kind == "admission":
		command, err = admissionCommandID(top.Accepted)
	case top.Kind == factKinds && top.Fact == workDecisionFact:
		command, err = decisionCommandID(top.Value)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("the command id of a %s line is unreadable: %w", top.Kind, err)
	}
	if command != "" { // an empty id read cleanly names no command; no lookup asks for one
		found(indexKey{id: command})
	}
	return nil
}

func admissionCommandID(accepted json.RawMessage) (seam.OpaqueID, error) {
	var value struct {
		CommandID seam.OpaqueID `json:"command_id"`
	}
	err := json.Unmarshal(accepted, &value)
	return value.CommandID, err
}

func decisionCommandID(value json.RawMessage) (seam.OpaqueID, error) {
	var decision struct {
		Decision struct {
			Command struct {
				CommandID seam.OpaqueID `json:"command_id"`
			} `json:"command"`
		} `json:"decision"`
	}
	err := json.Unmarshal(value, &decision)
	return decision.Decision.Command.CommandID, err
}
