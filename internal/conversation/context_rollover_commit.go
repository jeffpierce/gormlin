package conversation

import (
	"context"
	"time"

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
		// A retry after a commit whose successor facts did not all land
		// finishes that successor; a finished one is untouched.
		if view.Successor != nil {
			files, err := settledFiles(s.transcriptFiles)
			if err != nil {
				return seam.ContextRollover{}, err
			}
			var fact rolloverFact
			if found, err := files.ReadFact(ctx, string(view.Successor.ConversationID), factRollover, &fact); err != nil {
				return seam.ContextRollover{}, err
			} else if found && fact.Title != "" {
				if _, err = s.completeRolloverSuccessor(ctx, files, fact); err != nil {
					return seam.ContextRollover{}, err
				}
				s.finishRolloverLive(start, view.Predecessor.ConversationID, view.Successor.ConversationID)
			}
		}
		return view, nil
	}
	if view.Phase != "handoff_ready" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_missing", "Palace references and bootstrap must be retained before the successor is minted.")
	}
	current, err := readCoordinate(ctx, view.Predecessor.ConversationID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if err = rolloverHeadFence(ctx, start, current); err != nil {
		return seam.ContextRollover{}, retainRolloverFailure(ctx, commandID, err)
	}
	facts, err := readConversationFacts(ctx, current.ConversationID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	// The rollover fact is the first line of the successor's file: the
	// successor, its model choice and its workspace exist only after it.
	successor := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: current.StandingAgentID, HeadID: seam.NewOpaqueID(),
		Generation: 1} // the retained handoff is its generation 1 (writeRolloverHandoff)
	committed := view
	committed.Phase, committed.Successor, committed.Predecessor, committed.UpdatedAt = "committed", &successor, current, time.Now().UTC()
	fact := rolloverFact{View: committed, Start: start, Title: facts.Title + " (continued)", TitleSource: facts.TitleSource}
	if err = files.AppendFact(ctx, string(successor.ConversationID), factRollover, fact); err != nil {
		s.log.Error("conversation.context_rollover.fact_failed", "module", "conversation", "command_id", commandID,
			"successor_conversation_id", successor.ConversationID, "cause", err.Error())
		return seam.ContextRollover{}, err
	}
	hub.mu.Lock()
	record.view = committed
	view = committed
	hub.bootstraps[successor.ConversationID] = rolloverBootstrap{command: commandID, content: view.Bootstrap}
	hub.catalogRev++
	hub.mu.Unlock()
	if _, err = s.completeRolloverSuccessor(ctx, files, fact); err != nil {
		s.log.Error("conversation.context_rollover.successor_incomplete", "module", "conversation", "command_id", commandID,
			"successor_conversation_id", successor.ConversationID, "cause", err.Error())
		return seam.ContextRollover{}, err
	}
	s.finishRolloverLive(start, current.ConversationID, successor.ConversationID)
	hub.mu.Lock()
	hub.catalogRev++ // the successor is a listed conversation only now
	hub.mu.Unlock()
	s.log.Info("conversation.context_rollover.committed", "module", "conversation", "command_id", commandID,
		"predecessor_conversation_id", current.ConversationID, "successor_conversation_id", successor.ConversationID, "source_operation_id", start.SourceOperationID)
	return view, nil
}

// finishRolloverLive does the two successor steps that exist only in this
// process: the tab's pin and mute, and the move of still-pending inbox items.
// The pin and mute are written to the window's durable state; a pending item
// has no durable copy (its producer re-derives it along the committed rollover
// chain). A retried commit runs both again; both are idempotent.
func (s *Store) finishRolloverLive(start seam.ContextRolloverStart, predecessor, successor seam.OpaqueID) {
	if start.Attachment.AttachmentID != "" {
		st, err := hub.presentationOf(successor)
		if err == nil && st.revision == 0 {
			err = copyRolloverPresentation(start.Attachment, successor)
		}
		if err != nil {
			s.log.Error("conversation.context_rollover.presentation_failed", "module", "conversation",
				"successor_conversation_id", successor, "cause", err.Error())
		}
	}
	s.MovePendingInbox(predecessor, successor)
}

func rolloverHeadFence(ctx context.Context, start seam.ContextRolloverStart, current seam.ConversationCoordinate) error {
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

func copyRolloverWorkspace(ctx context.Context, from, to seam.OpaqueID) error {
	workspace, err := readWorkspace(ctx, from)
	if err != nil || workspace.Revision == 0 {
		return err
	}
	return hub.setWorkspace(to, workspaceEntry{Path: workspace.Path, Revision: workspace.Revision})
}

// copyRolloverPresentation carries the tab's saved pin and mute to the
// successor in the window's durable state.
func copyRolloverPresentation(attachment seam.AttachmentCoordinate, to seam.OpaqueID) error {
	st, err := hub.presentationOf(attachment.ConversationID)
	if err != nil || st.revision == 0 {
		return err
	}
	return hub.savePresentation(to, st, nil)
}
