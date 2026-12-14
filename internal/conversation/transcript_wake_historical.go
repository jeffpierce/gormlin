package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const HistoricalTranscriptWakeMargin = 5 * time.Minute

func (f *TranscriptFiles) historicalWake(ctx context.Context, id, source string, notBefore time.Time) (*TranscriptWake, error) {
	wake, _, err := f.historicalWakeStats(ctx, id, source, notBefore)
	return wake, err
}

func (f *TranscriptFiles) historicalWakeStats(ctx context.Context, id, source string, notBefore time.Time) (*TranscriptWake, transcriptScanStats, error) {
	_, transcript, err := f.path(id)
	if err != nil {
		return nil, transcriptScanStats{}, err
	}
	results := make(map[string]transcriptFileLine)
	assistants := make(map[string][]transcriptFileLine)
	var answer *TranscriptWake
	var copiedHead *Head
	var projectionErr error
	stats, err := f.scanTranscriptNewest(ctx, id, transcript, source, notBefore, func(line transcriptFileLine) bool {
		if line.Kind == factKinds && line.Fact == factHead {
			var head Head
			if json.Unmarshal(line.Value, &head) == nil {
				copiedHead = &head
			}
		}
		switch line.Kind {
		case "result":
			if _, found := results[line.OperationID]; !found {
				results[line.OperationID] = line
			}
			assistants[line.OperationID] = nil
		case "message":
			if line.Role == "assistant" {
				assistants[line.OperationID] = append(assistants[line.OperationID], line)
				return true
			}
			if line.Role != "user" || line.Message == nil {
				return true
			}
			var found *seam.InboxItem
			for i := range line.Message.InboxItems {
				if line.Message.InboxItems[i].SourceRef == source {
					found = &line.Message.InboxItems[i]
				}
			}
			if found == nil {
				dropPairedBodies(line.OperationID, assistants, results)
				return true
			}
			if line.OperationID == "" && line.Message.OperationID == "" {
				if copiedHead != nil {
					if wake, valid := historicalCopiedWakeForMessage(id, line, *found, *copiedHead, assistants); valid {
						answer = wake
						return false
					}
				}
				dropPairedBodies(line.OperationID, assistants, results)
				return true
			}
			operation := found.OperationID
			if operation == "" {
				operation = seam.OpaqueID(line.Message.OperationID)
			}
			result, ok := results[string(operation)]
			if !ok {
				dropPairedBodies(string(operation), assistants, results)
				return true
			}
			wake, valid, pairErr := historicalWakeForMessage(id, line, *found, result, assistants[string(operation)])
			if pairErr != nil {
				dropPairedBodies(string(operation), assistants, results)
				projectionErr = pairErr
				return false
			}
			if !valid {
				dropPairedBodies(string(operation), assistants, results)
				return true
			}
			answer = wake
			dropPairedBodies(string(operation), assistants, results)
			return false
		}
		return true
	}, true)
	if projectionErr != nil {
		return nil, stats, fmt.Errorf("historical wake projection unavailable for %q: %w", id, projectionErr)
	}
	if err != nil {
		return nil, stats, fmt.Errorf("read historical wake for %q: %w", id, err)
	}
	return answer, stats, nil
}

func dropPairedBodies(operation string, assistants map[string][]transcriptFileLine, results map[string]transcriptFileLine) {
	delete(assistants, operation)
	delete(results, operation)
}

func historicalCopiedWakeForMessage(id string, user transcriptFileLine, item seam.InboxItem, head Head, assistants map[string][]transcriptFileLine) (*TranscriptWake, bool) {
	if head.ConversationID != id || head.Generation != user.ConversationGeneration {
		return nil, false
	}
	for _, assistant := range assistants[""] {
		if assistant.Message == nil || assistant.ConversationGeneration != head.Generation || assistant.Message.MessageID != head.MessageID {
			continue
		}
		bodies := transcriptBodyIndex{assistants: map[string][]transcriptFileLine{"": {assistant}}, users: map[int64][]transcriptFileLine{user.ConversationGeneration: {user}}, byMessageID: map[string][]transcriptFileLine{}}
		pair, found := pairForAssistant(bodies, assistant)
		if found && pair[0].EntryID == user.EntryID {
			return &TranscriptWake{WorkOriginID: item.ItemID, OperationID: item.OperationID}, true
		}
	}
	return nil, false
}

func logTranscriptScanBound(source string, at, bound time.Time, direction string) {
	slog.Default().Debug("conversation transcript scan stopped at time bound", "module", "conversation",
		"source_ref", source, "line_at", at.UTC().Format(time.RFC3339Nano), "not_before", bound.UTC().Format(time.RFC3339Nano),
		"direction", direction, "cause", "line_older_than_margin", "effect", "scan_stops_at_boundary")
}

func historicalWakeForMessage(id string, line transcriptFileLine, item seam.InboxItem, result transcriptFileLine, assistants []transcriptFileLine) (*TranscriptWake, bool, error) {
	operation := item.OperationID
	if operation == "" {
		operation = seam.OpaqueID(line.Message.OperationID)
	}
	bodies := transcriptBodyIndex{assistants: map[string][]transcriptFileLine{string(operation): assistants}, users: map[int64][]transcriptFileLine{line.ConversationGeneration: {line}}, byMessageID: map[string][]transcriptFileLine{}}
	messageID, pair, err := historicalWakePair(id, result, bodies)
	if err != nil || !pair || messageID != line.Message.MessageID {
		return nil, false, err
	}
	wake := &TranscriptWake{WorkOriginID: item.ItemID, OperationID: operation}
	var decoded seam.Result
	if json.Unmarshal(result.Result, &decoded) == nil {
		wake.Result = &decoded
	}
	return wake, true, nil
}

// historicalWakePair applies the same operation/message pairing rule as the
// committed fold to the bounded evidence for this wake. Prior transcript
// generations are already durable predecessors; this checks the exact result
// publication and both bodies that can publish the matching wake.
func historicalWakePair(conversationID string, result transcriptFileLine, bodies transcriptBodyIndex) (string, bool, error) {
	var coordinates commitCoordinates
	if err := json.Unmarshal(result.Result, &coordinates); err != nil {
		return "", false, err
	}
	if coordinates.Generation == nil && result.ConversationGeneration != 0 {
		generation := result.ConversationGeneration
		coordinates.Generation = &generation
	}
	if coordinates.HeadID == "" {
		return "", false, nil
	}
	pair, found := resultPair(bodies, result, coordinates)
	if !found || pair[0].Message == nil {
		return "", false, nil
	}
	return pair[0].Message.MessageID, true, nil
}
