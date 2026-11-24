package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ConversationHistoryReader = (*Store)(nil)

func (s *Store) ReadConversationHistory(ctx context.Context, request seam.ConversationHistoryRequest) (seam.ConversationHistoryPage, error) {
	cursor, err := decodeHistoryCursor(request.OlderCursor)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	attachment, err := historyAttachment(request.Endpoint, request.ConversationID, cursor.AttachmentID)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	snapshot, err := files.captureHistory(ctx, attachment, cursor, nil, false)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	return s.historyPage(attachment.ConversationID, snapshot)
}

// Resolve the registered endpoint and its open conversation attachment
// together. The cursor cannot be used through a different window or phone.
func historyAttachment(endpoint seam.SurfaceEndpoint, conversationID, attachmentID seam.OpaqueID) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if saved := live.endpoints[endpoint.EndpointID]; saved != nil && saved.endpoint == endpoint && !saved.closed && !saved.closing {
		if attachmentID != "" {
			if a := live.attachments[attachmentID]; a != nil && a.EndpointID == endpoint.EndpointID && a.ConversationID == conversationID && !a.Closed {
				return *a, nil
			}
		} else {
			for _, a := range live.attachments {
				if a.EndpointID == endpoint.EndpointID && a.ConversationID == conversationID && !a.Closed {
					return *a, nil
				}
			}
		}
	}
	return seam.ConversationAttachment{}, journalError(seam.CodeAttachmentStale, "history_attachment_closed", "Reopen this conversation to read its saved history.")
}

func (s *Store) historyPage(conversationID seam.OpaqueID, snapshot historySnapshot) (seam.ConversationHistoryPage, error) {
	page := seam.ConversationHistoryPage{Items: make([]seam.ConversationHistoryItem, 0, len(snapshot.groups))}
	var err error
	page.OlderCursor, err = snapshot.next.encode()
	if err != nil {
		return page, err
	}
	transcript := Transcript{ConversationID: string(conversationID)}
	for _, group := range snapshot.groups {
		if group.pair[0].Message != nil {
			transcript.Messages = append(transcript.Messages, sharedMessage(group.pair[0].Message), sharedMessage(group.pair[1].Message))
		}
	}
	projected, err := transcriptToSeam(transcript)
	if err != nil {
		return page, err
	}
	s.declareLegacyChildResults(&projected)
	entryIndex := 0
	for _, group := range snapshot.groups {
		item := seam.ConversationHistoryItem{EntryID: group.line.EntryID}
		if group.pair[0].Message != nil {
			item.Entries = projected.Entries[entryIndex : entryIndex+1]
			entryIndex++
		}
		if group.line.Kind == "result" && (len(item.Entries) == 0 || item.Entries[0].PartialCommitted) {
			item.TerminalFrames, err = historyTerminalFrames(conversationID, group.line, group.admission)
			if err != nil {
				return page, err
			}
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}

func historyTerminalFrames(conversationID seam.OpaqueID, line, admission transcriptFileLine) ([]seam.ConversationFrame, error) {
	var result seam.Result
	if err := json.Unmarshal(line.Result, &result); err != nil {
		return nil, fmt.Errorf("decode saved result %s: %w", line.EntryID, err)
	}
	result.Delivery = nil
	payload, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var frames []seam.ConversationFrame
	if accepted, ok := acceptedFrameFromAdmission(AdmissionLine{EntryID: admission.EntryID, Accepted: admission.Accepted,
		OperationID: admission.OperationID, At: admission.At}, conversationID); ok {
		frames = append(frames, accepted)
	}
	frames = append(frames, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: seam.OpaqueID(line.EntryID), ConversationID: conversationID},
		OperationID: seam.OpaqueID(line.OperationID), SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: payload, CreatedAt: line.At})
	return frames, nil
}
