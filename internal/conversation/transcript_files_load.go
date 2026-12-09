package conversation

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// transcriptParseHook, when a test sets it, runs once per parse after the first
// line has been read, with the file open and the caller's locks held. It is nil
// in production; tests use it to hold a parse mid-way and check what else can
// run meanwhile.
var transcriptParseHook func(conversationID string)

func loadTranscriptFile(path, conversationID, transcriptID string) (*transcriptFileState, error) {
	return readTranscriptFile(path, conversationID, transcriptID, false)
}

// strict inspection refuses missing files and torn tails rather than presenting
// an incomplete durable snapshot as a successful dump. Normal replay is unchanged.
func readTranscriptFile(path, conversationID, transcriptID string, strict bool) (state *transcriptFileState, err error) {
	state = &transcriptFileState{byID: make(map[string]transcriptFileLine)}
	file, _, err := openTranscriptStream(path)
	if errors.Is(err, os.ErrNotExist) && !strict {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open conversation transcript %q: %w", transcriptID, err)
	}
	defer func() {
		if closeErr := file.Close(); strict && closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close conversation transcript %q: %w", transcriptID, closeErr))
		}
	}()
	reader := bufio.NewReader(file)
	for lineNumber := 1; ; lineNumber++ {
		if lineNumber == 2 && transcriptParseHook != nil {
			transcriptParseHook(conversationID)
		}
		raw, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, fmt.Errorf("read conversation transcript %q: %w", transcriptID, readErr)
		}
		if len(raw) > 0 {
			terminated := raw[len(raw)-1] == '\n'
			if !terminated {
				if strict {
					return nil, fmt.Errorf("conversation transcript %q has an incomplete final line %d; read-only dump did not repair it: %w", transcriptID, lineNumber, errors.Join(io.ErrUnexpectedEOF, readErr))
				}
				state.tailUncertain = true
				break // Ignore only a torn final JSONL line.
			}
			line, err := decodeTranscriptLine(raw, lineNumber, conversationID, transcriptID)
			if err != nil {
				return nil, err
			}
			if _, exists := state.byID[line.EntryID]; exists {
				return nil, fmt.Errorf("conversation transcript %q repeats entry %s", transcriptID, line.EntryID)
			}
			state.byID[line.EntryID] = line
			state.ordered = append(state.ordered, line)
		}
		if readErr != nil {
			break
		}
	}
	return state, nil
}

// decodeTranscriptLine reads and validates one complete line (its newline is
// optional). The whole-file load and a read of one line at a known offset
// (transcript_line_index.go) share it, so both accept exactly the same lines.
func decodeTranscriptLine(raw []byte, lineNumber int, conversationID, transcriptID string) (transcriptFileLine, error) {
	var line transcriptFileLine
	body := bytes.TrimSuffix(raw, []byte{'\n'})
	if err := json.Unmarshal(body, &line); err != nil {
		if lineNumber <= 0 {
			return line, fmt.Errorf("decode conversation transcript %q at byte offset %d: %w", transcriptID, -lineNumber-1, err)
		}
		return line, fmt.Errorf("decode conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
	}
	// Historical writers sometimes stated the operation only on the
	// envelope or only on its message. Missing is not conflicting evidence.
	if line.Kind == "message" && line.Message != nil {
		if line.OperationID == "" {
			line.OperationID = line.Message.OperationID
		}
		if line.Message.OperationID == "" {
			line.Message.OperationID = line.OperationID
		}
	}
	if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
		return line, fmt.Errorf("validate conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
	}
	return line, nil
}

func validateTranscriptLine(line transcriptFileLine, conversationID, transcriptID string) error {
	if line.Version != transcriptFileVersion || line.ConversationID != conversationID || line.TranscriptID != transcriptID || line.EntryID == "" {
		return errors.New("identity or format version mismatch")
	}
	switch line.Kind {
	case "message":
		if line.Message == nil || line.Message.MessageID == "" || line.Message.ConversationID != conversationID ||
			line.Message.OperationID != line.OperationID ||
			line.Message.Generation != line.ConversationGeneration || line.Message.Role != line.Role ||
			(line.Role != "user" && line.Role != "assistant") || len(line.Message.Content) == 0 {
			return errors.New("malformed message entry")
		}
	case "result":
		if line.OperationID == "" || len(line.Result) == 0 {
			return errors.New("malformed terminal result entry")
		}
	case "admission":
		if line.OperationID == "" || len(line.Accepted) == 0 {
			return errors.New("malformed admission entry")
		}
	case "fact":
		if line.Fact == "" || len(line.Value) == 0 {
			return errors.New("malformed conversation fact entry")
		}
	default:
		return errors.New("unknown transcript entry kind")
	}
	return nil
}
