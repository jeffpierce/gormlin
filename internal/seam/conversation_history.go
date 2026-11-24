package seam

import "context"

// ConversationHistoryRequest reads older durable history for this endpoint's
// already-open conversation. The cursor carries the observation to continue.
type ConversationHistoryRequest struct {
	Endpoint       SurfaceEndpoint `json:"-"`
	ConversationID OpaqueID        `json:"conversation_id"`
	OlderCursor    string          `json:"older_cursor"`
}

type ConversationHistoryPage struct {
	Items       []ConversationHistoryItem `json:"items"`
	OlderCursor string                    `json:"older_cursor,omitempty"`
}

// A committed turn keeps its input and response together. A terminal-only
// turn contains the retained admission, when present, and its terminal result.
// TerminalFrames are historical presentation evidence, not delivery frames.
type ConversationHistoryItem struct {
	EntryID        string              `json:"entry_id"`
	Entries        []TranscriptEntry   `json:"entries,omitempty"`
	TerminalFrames []ConversationFrame `json:"terminal_frames,omitempty"`
}

type ConversationHistoryReader interface {
	ReadConversationHistory(context.Context, ConversationHistoryRequest) (ConversationHistoryPage, error)
}
