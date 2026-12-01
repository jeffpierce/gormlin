package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadHistoricalTranscriptWake reads committed wake evidence along the retained
// inbox lineage, including archived transcripts. Missing/unreadable files never
// become an empty cached transcript or proof that no prior effect occurred.
func (s *Store) ReadHistoricalTranscriptWake(ctx context.Context, parent seam.ConversationCoordinate, sourceRef string) (*TranscriptWake, error) {
	return s.ReadHistoricalTranscriptWakeSince(ctx, parent, sourceRef, time.Time{})
}

// ReadHistoricalTranscriptWakeSince is ReadHistoricalTranscriptWake with the
// earliest possible transcript write time for this wake. A scan stops at that
// boundary after checking every complete line at or after it.
func (s *Store) ReadHistoricalTranscriptWakeSince(ctx context.Context, parent seam.ConversationCoordinate, sourceRef string, notBefore time.Time) (*TranscriptWake, error) {
	if sourceRef == "" {
		return nil, fmt.Errorf("conversation: historical wake source is empty")
	}
	coordinates, err := s.ReadInboxLineageRead(ctx, parent)
	if err != nil {
		return nil, err
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	var found *TranscriptWake
	for _, coordinate := range coordinates {
		wake, err := files.historicalWake(ctx, string(coordinate.ConversationID), sourceRef, notBefore)
		if err != nil {
			return nil, err
		}
		if wake == nil {
			continue
		}
		if found != nil && (found.WorkOriginID != wake.WorkOriginID || found.OperationID != wake.OperationID) {
			return nil, fmt.Errorf("conversation: historical wake source has conflicting committed identities")
		}
		found = wake
	}
	return found, nil
}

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
	var pending *transcriptFileLine
	var pendingItem *seam.InboxItem
	var projectionErr error
	stats, err := f.scanTranscriptNewest(ctx, id, transcript, source, notBefore, func(line transcriptFileLine, newestFirst bool) bool {
		if !notBefore.IsZero() && !line.At.IsZero() && line.At.Before(notBefore) {
			return !newestFirst
		}
		switch line.Kind {
		case "result":
			if newestFirst {
				if _, found := results[line.OperationID]; !found {
					results[line.OperationID] = line
				}
				assistants[line.OperationID] = nil // only bodies before this publication can support it
			} else {
				results[line.OperationID] = line
			}
			if !newestFirst && pending != nil && pendingItem != nil {
				operation := pendingItem.OperationID
				if operation == "" {
					operation = seam.OpaqueID(pending.Message.OperationID)
				}
				if string(operation) == line.OperationID {
					wake, valid, wakeErr := historicalWakeForMessage(id, *pending, *pendingItem, line, assistants[string(operation)])
					if wakeErr != nil {
						projectionErr = wakeErr
						return false
					}
					if valid {
						answer = wake
					}
				}
			}
			if answer != nil && string(answer.OperationID) == line.OperationID {
				var decoded seam.Result
				if json.Unmarshal(line.Result, &decoded) == nil {
					answer.Result = &decoded
				}
			}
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
				return true
			}
			if !newestFirst {
				copyLine, copyItem := line, *found
				pending, pendingItem = &copyLine, &copyItem
				return true
			}
			operation := found.OperationID
			if operation == "" {
				operation = seam.OpaqueID(line.Message.OperationID)
			}
			result, ok := results[string(operation)]
			if !ok {
				return true
			}
			wake, valid, pairErr := historicalWakeForMessage(id, line, *found, result, assistants[string(operation)])
			if pairErr != nil {
				projectionErr = pairErr
				return false
			}
			if !valid {
				return true
			}
			answer = wake
			return !newestFirst
		}
		return true
	})
	if projectionErr != nil {
		return nil, stats, fmt.Errorf("historical wake projection unavailable for %q: %w", id, projectionErr)
	}
	if err != nil {
		return nil, stats, fmt.Errorf("historical wake evidence unavailable for %q: %w", id, err)
	}
	return answer, stats, nil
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
	if coordinates.ConversationID != "" && coordinates.ConversationID != conversationID || coordinates.OperationID != "" && coordinates.OperationID != result.OperationID {
		return "", false, fmt.Errorf("result %s has conflicting operation or conversation coordinates", result.EntryID)
	}
	if coordinates.Generation != nil && result.ConversationGeneration != 0 && *coordinates.Generation != result.ConversationGeneration {
		return "", false, fmt.Errorf("result %s has conflicting generation coordinates", result.EntryID)
	}
	if coordinates.Generation == nil && result.ConversationGeneration != 0 {
		generation := result.ConversationGeneration
		coordinates.Generation = &generation
	}
	if coordinates.HeadID == "" {
		return "", false, nil
	}
	pair, found, err := resultPair(bodies, result, coordinates)
	if err != nil || !found {
		return "", false, err
	}
	if pair[1].ConversationID != conversationID || pair[1].OperationID != result.OperationID {
		return "", false, nil
	}
	return pair[0].Message.MessageID, true, nil
}
