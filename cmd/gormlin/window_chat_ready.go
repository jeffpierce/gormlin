package main

import (
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both readiness phases describe the same endpoint and process. Early chat
// serves the saved window and journal while the live send owners start.
func (w *windowStartup) prepareChatReadiness() bridge.Deps {
	w.chatPaint = newBrowserPaintGate(w.log, browserPaintTimeout)
	w.chatReady = &hostReady{
		ChatOnly: true, HostIncarnation: string(seam.NewOpaqueID()), Schema: hostwire.SchemaHostReady,
		Endpoint: &w.surface.Endpoint, StandingRoute: &w.surface.Route, Attachment: &w.surface.Attachment,
		ConfigRevision: w.d.rev.Revision, WorkspaceRoot: w.d.workspaceRoot, WorkspaceSource: w.d.workspaceSource,
		Bindings: []hostReadyBinding{}, RegisteredTools: []hostReadyTool{},
		Standing: hostReadyStanding{
			StandingAgentID: string(w.surface.Conversation.StandingAgentID),
			ConversationID:  string(w.surface.Conversation.ConversationID),
			HeadID:          string(w.surface.Conversation.HeadID), Generation: w.surface.Conversation.Generation,
		},
	}
	return bridge.Deps{
		ChatOnly: true, ChatFirstPaint: w.chatPaint.Paint, Endpoint: &w.surface.Endpoint,
		Conversations: w.store, Journal: w.store, Lanes: w.lanes, Log: w.log,
	}
}

func (w *windowStartup) postChatReady() {
	if w.chatReady == nil {
		return
	}
	if err := w.gate.PostReady(*w.chatReady); err != nil {
		w.log.Warn("saved chat ready post failed", "module", "cli", "receipt", true,
			"stage", "chat-ready", "cause", err.Error(), "effect", "saved chat waits for a page repost")
		return
	}
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "chat-ready",
		"endpoint_id", w.surface.Endpoint.EndpointID, "conversation_id", w.chatReady.Standing.ConversationID,
		"host_incarnation", w.chatReady.HostIncarnation,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
}
