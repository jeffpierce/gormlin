package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// The owner is a creation fact. A result commits the head even if writing
// the following head fact failed. Old results can name the owner themselves
// and leave the generation on the immediately preceding assistant message.
const coordinateTailBytes = 64 << 10

func (f *TranscriptFiles) readCoordinate(ctx context.Context, id string) (head Head, owner string, read int64, source string, found bool, err error) {
	path, transcript, err := f.path(id)
	if err != nil {
		return Head{}, "", 0, "path", false, err
	}
	lines, read, err := readTranscriptHead(path, id, transcript)
	if errors.Is(err, os.ErrNotExist) {
		return Head{}, "", 0, "missing", false, nil
	}
	if err != nil {
		return Head{}, "", read, "head", false, err
	}
	owner, err = ownerOfLines(id, lines)
	if err != nil {
		return Head{}, "", read, "head", false, err
	}
	file, err := openTranscriptBody(path)
	if err != nil {
		return Head{}, owner, read, "tail", false, err
	}
	defer file.Close()
	cursor := file.backward(0)
	var stats transcriptScanStats
	var resultOp string
	needAssistant := false
	visit := func(raw []byte, off int64) bool {
		if lineKind(raw) == "message" && !needAssistant {
			return true
		}
		line, decodeErr := decodeTranscriptLine(raw, -int(off)-1, id, transcript)
		if decodeErr != nil {
			logUnreadableLine(id, "coordinate", decodeErr)
			return true
		}
		switch {
		case line.Kind == factKinds && line.Fact == factHead:
			var h Head
			if json.Unmarshal(line.Value, &h) == nil && h.HeadID != "" && h.Generation >= 0 && (!found || h.Generation > head.Generation) {
				h.ConversationID = id
				head, found, needAssistant = h, true, false
			}
		case line.Kind == "result":
			var r struct {
				commitCoordinates
				Owner string `json:"standing_agent_id"`
			}
			if json.Unmarshal(line.Result, &r) != nil {
				return true
			}
			if owner == "" {
				owner = r.Owner
			}
			if r.HeadID != "" {
				generation := line.ConversationGeneration
				if r.Generation != nil && *r.Generation > 0 {
					generation = *r.Generation
				}
				if !found || generation > head.Generation {
					head = makeHead(id, r.HeadID, generation, "", line.At)
					found, needAssistant, resultOp = true, true, line.OperationID
				}
			}
		case needAssistant && line.Kind == "message" && line.Role == "assistant" && (resultOp == "" || line.OperationID == resultOp):
			if head.Generation == 0 {
				head.Generation = line.ConversationGeneration
			}
			head.MessageID = line.Message.MessageID
			needAssistant = false
		}
		return true
	}
	for cursor.pos > 0 {
		if err := ctx.Err(); err != nil {
			return Head{}, owner, read + stats.bytes, file.source, false, err
		}
		_, err := cursor.step(coordinateTailBytes, &stats, visit)
		if err != nil {
			return Head{}, owner, read + stats.bytes, file.source, false, err
		}
		if found && head.Generation > 0 && !needAssistant && owner != "" {
			break
		}
	}
	return head, owner, read + stats.bytes, file.source, found, nil
}

func ownerOfLines(conversationID string, lines []transcriptFileLine) (string, error) {
	last := -1
	for i, line := range lines {
		if line.Kind == factKinds && line.Fact == factRoot {
			last = i
		}
	}
	if last < 0 {
		return "", nil
	}
	var root ConversationRoot
	if err := json.Unmarshal(lines[last].Value, &root); err != nil {
		return "", fmt.Errorf("decode conversation fact %q for %s: %w", factRoot, conversationID, err)
	}
	return root.StandingAgentID, nil
}
