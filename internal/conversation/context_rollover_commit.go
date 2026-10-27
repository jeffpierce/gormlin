package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainContextRolloverHandoff keeps the coordinator-owned Palace references
// and the exact bootstrap before any successor is created.
func (s *Store) RetainContextRolloverHandoff(ctx context.Context, in seam.ContextRolloverCommit) (seam.ContextRollover, error) {
	if in.CommandID == "" || in.SessionMemoryRef == "" || in.HandoffMemoryRef == "" || in.Bootstrap == "" || len(in.Bootstrap) > 2<<20 {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_handoff", "Rollover handoff needs durable session and handoff references plus bounded bootstrap content.")
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	record, ok := hub.rollovers[in.CommandID]
	if !ok {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The rollover intent is unavailable.")
	}
	view := &record.view
	if view.Phase == "handoff_ready" || view.Phase == "committed" {
		if view.SessionMemoryRef != in.SessionMemoryRef || view.HandoffMemoryRef != in.HandoffMemoryRef || view.Bootstrap != in.Bootstrap {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_reused", "The rollover already retained different Palace references or bootstrap content.")
		}
		return *view, nil
	}
	if view.Phase != "started" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_phase", "The rollover is not ready to retain its handoff.")
	}
	view.Phase, view.SessionMemoryRef, view.HandoffMemoryRef, view.Bootstrap = "handoff_ready", in.SessionMemoryRef, in.HandoffMemoryRef, in.Bootstrap
	view.UpdatedAt = time.Now().UTC()
	s.log.Info("conversation.context_rollover.handoff_retained", "module", "conversation", "command_id", in.CommandID,
		"session_memory_ref", in.SessionMemoryRef, "handoff_memory_ref", in.HandoffMemoryRef, "bootstrap_bytes", len(in.Bootstrap))
	return *view, nil
}

// CommitContextRollover mints one clean successor and rehomes only
// still-pending inbox items. The transcript and all uncertain/delivered items
// stay on the predecessor; no message or dispatch is invented here.
func (s *Store) CommitContextRollover(ctx context.Context, commandID seam.OpaqueID) (seam.ContextRollover, error) {
	// A source operation can remain marked active if the host stopped between
	// its terminal result and this rollover commit. Reconcile only that exact
	// operation through the existing liveness owner first.
	if err := s.reconcileRolloverSource(ctx, commandID); err != nil {
		return seam.ContextRollover{}, err
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	hub.mu.Lock()
	record, ok := hub.rollovers[commandID]
	var view seam.ContextRollover
	var start seam.ContextRolloverStart
	if ok {
		view, start = record.view, record.start
	}
	hub.mu.Unlock()
	if !ok {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The rollover intent is unavailable.")
	}
	if view.Phase == "committed" {
		return view, nil
	}
	if view.Phase != "handoff_ready" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_missing", "Palace references and bootstrap must be retained before the successor is minted.")
	}
	current, err := coordinateTx(ctx, nil, view.Predecessor.ConversationID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if err = rolloverHeadFenceTx(ctx, nil, start, current); err != nil {
		return seam.ContextRollover{}, retainRolloverFailure(ctx, nil, commandID, err)
	}
	facts, err := readConversationFacts(ctx, current.ConversationID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	successor, err := createRootWithTitleSourceTx(ctx, nil, current.StandingAgentID, facts.Title+" (continued)", facts.TitleSource)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if err = copyRolloverWorkspaceTx(ctx, nil, current.ConversationID, successor.ConversationID); err != nil {
		return seam.ContextRollover{}, err
	}
	if _, err = copyModelChoiceTx(ctx, nil, current.ConversationID, successor.ConversationID); err != nil {
		return seam.ContextRollover{}, err
	}
	if start.Attachment.AttachmentID != "" {
		copyRolloverPresentation(start.Attachment, successor.ConversationID)
	}
	if err = repointPendingInbox(ctx, current.ConversationID, successor.ConversationID); err != nil {
		return seam.ContextRollover{}, err
	}
	hub.mu.Lock()
	record.view.Phase, record.view.Successor, record.view.Predecessor, record.view.UpdatedAt = "committed", &successor, current, time.Now().UTC()
	view = record.view
	hub.bootstraps[successor.ConversationID] = rolloverBootstrap{command: commandID, content: view.Bootstrap}
	hub.catalogRev++
	hub.mu.Unlock()
	s.log.Info("conversation.context_rollover.committed", "module", "conversation", "command_id", commandID,
		"predecessor_conversation_id", current.ConversationID, "successor_conversation_id", successor.ConversationID, "source_operation_id", start.SourceOperationID)
	return view, nil
}

func rolloverHeadFenceTx(ctx context.Context, _ *ledger.WriteTx, start seam.ContextRolloverStart, current seam.ConversationCoordinate) error {
	_, running, err := runningDispatchOf(ctx, current.ConversationID)
	if err != nil {
		return err
	}
	if current.HeadID == start.ExpectedHeadID && current.Generation == start.ExpectedGeneration {
		if running {
			return catalogError(seam.CodeConversationBusy, "context_rollover_active_operation", "The predecessor still has an active operation; finish or stop it before committing rollover.")
		}
		return nil
	}
	if start.SourceOperationID != "" && current.Generation == start.ExpectedGeneration+1 && !running {
		facts, factsErr := readDispatchFacts(ctx, start.SourceOperationID)
		if factsErr != nil {
			return factsErr
		}
		if facts.Found && facts.ConversationID == current.ConversationID && facts.State == "completed" && !facts.Active &&
			facts.ExpectedHeadID == start.ExpectedHeadID && facts.ExpectedGeneration == start.ExpectedGeneration {
			return nil
		}
	}
	return catalogError(seam.CodeCatalogStale, "context_rollover_head_changed", "The predecessor head changed outside the named rollover source operation.")
}

func copyRolloverWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, from, to seam.OpaqueID) error {
	workspace, err := readWorkspaceTx(ctx, tx, from)
	if err != nil || workspace.Revision == 0 {
		return err
	}
	return hub.setWorkspace(to, workspaceEntry{Path: workspace.Path, Revision: workspace.Revision})
}

// copyRolloverPresentation carries the tab's pin and mute to the successor.
func copyRolloverPresentation(attachment seam.AttachmentCoordinate, to seam.OpaqueID) {
	st := hub.presentationOf(attachment.Endpoint, attachment.ConversationID)
	if st.revision == 0 {
		return
	}
	hub.setPresentation(attachment.Endpoint, to, st)
}
