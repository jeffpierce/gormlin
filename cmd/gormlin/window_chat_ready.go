package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both readiness phases describe the same endpoint and process. Early chat
// serves the saved window and journal while the live send owners start.
func (w *windowStartup) prepareChatReadiness() bridge.Deps {
	w.goalStore = goals.NewStore(w.d.homes, goalruntime.NewTargetResolver(w.store), w.log)
	w.store.SetInboxSourcePolicy(w.goalStore.InboxLifecycleCause)
	w.goalStore.SetMoveModelChoiceInheritor(w.store)
	w.startupGoals = goalruntime.New(w.goalStore, dagMessageCancel{w})
	w.startupGoals.SetActiveTimeHome(w.d.homes) // shared with the normal runtime over the same goal store
	w.startupGoals.SetGoalChildAttributionSourceReader(w.store)
	w.startupGoals.SetGoalOperationStateReader(w.store)
	w.startupGoals.SetChildStopper(goalChildStopper(w.ctx, w.store, dagMessageCancel{w}, w.startupGoals))
	if w.jobs != nil {
		w.startupGoals.SetChildJobCanceller(goalChildJobCanceller(w.jobs, w.surface.Endpoint))
	}
	if w.startupDAG != nil {
		w.startupGoals.SetDAGRunStopper(goalDAGRunStopper(w.startupDAG, w.surface.Endpoint))
		w.startupGoals.SetGoalDAGRunReader(w.dagStore)
	}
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
		Conversations: w.store, Journal: w.store, Lanes: w.lanes, Log: w.log, GoalAuthority: w.startupGoalAuthority(),
		ImageNotPresented: func(ctx context.Context, coordinate seam.AttachmentCoordinate, note, digest, cause string) (string, error) {
			return message.QueueImagePresentationNotice(ctx, w.store, coordinate, note, digest, cause)
		},
	}
}

type startupGoalAuthority struct {
	seam.GoalAuthority
	runtime *goalruntime.Runtime
}

func (a startupGoalAuthority) ApplyGoal(ctx context.Context, cmd seam.GoalCommand, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
	caller.StartupResume = cmd.Action == seam.GoalResume
	return a.runtime.ApplyGoal(ctx, cmd, caller)
}

func (w *windowStartup) startupGoalAuthority() seam.GoalAuthority {
	return startupGoalAuthority{GoalAuthority: w.goalStore, runtime: w.startupGoals}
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
