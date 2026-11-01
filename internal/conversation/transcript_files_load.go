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

func loadTranscriptFile(path, conversationID, transcriptID string) (*transcriptFileState, error) {
	state := &transcriptFileState{byID: make(map[string]transcriptFileLine)}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open conversation transcript %q: %w", transcriptID, err)
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for lineNumber := 1; ; lineNumber++ {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 {
			terminated := raw[len(raw)-1] == '\n'
			if !terminated {
				break // Ignore only a torn final JSONL line.
			}
			var line transcriptFileLine
			body := bytes.TrimSuffix(raw, []byte{'\n'})
			if err := json.Unmarshal(body, &line); err != nil {
				return nil, fmt.Errorf("decode conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
			}
			if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
				return nil, fmt.Errorf("validate conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
			}
			if _, exists := state.byID[line.EntryID]; exists {
				return nil, fmt.Errorf("conversation transcript %q repeats entry %s", transcriptID, line.EntryID)
			}
			state.byID[line.EntryID] = line
			state.ordered = append(state.ordered, line)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, fmt.Errorf("read conversation transcript %q: %w", transcriptID, readErr)
		}
	}
	return state, nil
}

func validateTranscriptLine(line transcriptFileLine, conversationID, transcriptID string) error {
	if line.Version != transcriptFileVersion || line.ConversationID != conversationID || line.TranscriptID != transcriptID || line.EntryID == "" {
		return errors.New("identity or format version mismatch")
	}
	switch line.Kind {
	case "message":
		if line.Message == nil || line.Message.MessageID == "" || line.Message.ConversationID != conversationID ||
			line.Message.Generation != line.ConversationGeneration || line.Message.Role != line.Role ||
			(line.Role != "user" && line.Role != "assistant") || len(line.Message.Content) == 0 {
			return errors.New("malformed message entry")
		}
	case "result":
		if line.OperationID == "" || len(line.Result) == 0 || line.InputDigest == "" {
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
