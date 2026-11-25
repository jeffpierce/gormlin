package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// phoneHistoryGroups is how many saved turns a phone gets per history read:
// the newest ones on attach, then the same amount per "older" request. A turn
// with tool work is hundreds of KB, and the phone is on Wi-Fi (Jeff, Tue
// 2026-11-24: 19 messages made a 9 MB attach).
const phoneHistoryGroups = 8

// phoneJournal is the journal a remote viewer's bridge reads saved history
// through. It keeps the host journal's behavior and shapes only the history
// reads: a smaller newest-first page, and no second copy of the reply.
type phoneJournal struct {
	seam.DispatchJournal
	log *slog.Logger
}

func newPhoneJournal(journal seam.DispatchJournal, log *slog.Logger) seam.DispatchJournal {
	if journal == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	return phoneJournal{DispatchJournal: journal, log: log}
}

func (j phoneJournal) HydrateConversation(ctx context.Context, request seam.ConversationHydrateRequest) (seam.ConversationHydration, error) {
	// An older cached phone page asks for the whole legacy history and cannot
	// page; it keeps its reply shape.
	if request.PagedHistory {
		ctx = conversation.WithHistoryLimit(ctx, phoneHistoryGroups)
	}
	out, err := j.DispatchJournal.HydrateConversation(ctx, request)
	if err == nil && out.History != nil {
		j.shape("attach", request.ConversationID, request.Endpoint.EndpointID, out.History)
	}
	return out, err
}

func (j phoneJournal) ReadConversationHistory(ctx context.Context, request seam.ConversationHistoryRequest) (seam.ConversationHistoryPage, error) {
	reader, ok := j.DispatchJournal.(seam.ConversationHistoryReader)
	if !ok {
		return seam.ConversationHistoryPage{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Saved conversation history is unavailable."}
	}
	page, err := reader.ReadConversationHistory(conversation.WithHistoryLimit(ctx, phoneHistoryGroups), request)
	if err == nil {
		j.shape("older", request.ConversationID, request.Endpoint.EndpointID, &page)
	}
	return page, err
}

// shape drops each entry's Response when its WorkingTurns already carry the
// same content: the transcript renders the working turns first and reads
// Response only when there are none (frontend transcriptCanonical.ts
// entryRows, workingResponseContent), so the copy was dead weight on the wire.
func (j phoneJournal) shape(call string, conversationID seam.OpaqueID, endpointID seam.OpaqueID, page *seam.ConversationHistoryPage) {
	entries, elided, saved := 0, 0, 0
	for i := range page.Items {
		for k := range page.Items[i].Entries {
			entries++
			entry := &page.Items[i].Entries[k]
			if entry.Response == nil || !rendersFromWorkingTurns(entry.WorkingTurns) {
				continue
			}
			if raw, err := json.Marshal(entry.Response); err == nil {
				saved += len(raw)
			}
			entry.Response = nil
			elided++
		}
	}
	j.log.Info("phone history shaped", "module", "bridge", "receipt", true, "call", call,
		"conversation_id", conversationID, "endpoint_id", endpointID, "history_limit", phoneHistoryGroups,
		"history_items", len(page.Items), "has_older", page.OlderCursor != "", "entries", entries,
		"responses_elided", elided, "response_bytes_elided", saved)
}

// rendersFromWorkingTurns mirrors workingResponseContent in the frontend: a
// turn after the accepted input (sequence 0) that has content blocks.
func rendersFromWorkingTurns(working *seam.WorkingTurnSequence) bool {
	if working == nil {
		return false
	}
	for _, turn := range working.Turns {
		if turn.Sequence != 0 && len(turn.Content.Blocks) > 0 {
			return true
		}
	}
	return false
}
