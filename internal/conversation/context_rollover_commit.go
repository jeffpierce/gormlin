package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainContextRolloverHandoff keeps the coordinator-owned Palace references
// and the exact bootstrap before any successor is created.
func (s *Store) RetainContextRolloverHandoff(ctx context.Context, in seam.ContextRolloverCommit) (seam.ContextRollover, error) {
	if in.CommandID == "" || in.SessionMemoryRef == "" || in.HandoffMemoryRef == "" || in.Bootstrap == "" || len(in.Bootstrap) > 2<<20 {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_handoff", "Rollover handoff needs durable session and handoff references plus bounded bootstrap content.")
	}
	// The old tab shows 'Closeout saved' from its context status read, which
	// runs on the predecessor's activity push: push it once the lock is released.
	var changed string
	defer func() {
		if changed != "" {
			notifyActivityContext(ctx, changed)
		}
	}()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	record, ok := hub.rollovers[in.CommandID]
	if !ok {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The rollover intent is unavailable.")
	}
	if record.preparing {
		return seam.ContextRollover{}, admissionConflict("context_rollover_preparing", "The closeout is still being saved. Retry after it is resolved.")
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
	changed = string(view.Predecessor.ConversationID)
	s.log.Info("conversation.context_rollover.handoff_retained", "module", "conversation", "command_id", in.CommandID,
		"session_memory_ref", in.SessionMemoryRef, "handoff_memory_ref", in.HandoffMemoryRef, "bootstrap_bytes", len(in.Bootstrap))
	return *view, nil
}

// CommitContextRollover continues a chat in place (context_handoff_inplace.go).
// For a work invocation it mints one clean successor and rehomes only
// still-pending inbox items. The transcript and all uncertain/delivered items
// stay on the predecessor; no message or dispatch is invented here.
func (s *Store) CommitContextRollover(ctx context.Context, commandID seam.OpaqueID) (seam.ContextRollover, error) {
	// A source operation can remain marked active if the host stopped between
	// its terminal result and this rollover commit. Reconcile only that exact
	// operation through the existing liveness owner first.
	if err := s.reconcileRolloverSource(ctx, commandID); err != nil {
		return seam.ContextRollover{}, err
	}
	if rolloverContinuesInPlace(commandID) {
		return s.commitContextRolloverInPlace(ctx, commandID)
	}
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	hub.action.Lock()
	defer hub.action.Unlock()
	// Keep committed successor publication and inbox rehome ordered with wake
	// binding. Neither owner waits for this mutex while holding hub.mu.
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	hub.mu.Lock()
	record, ok := hub.rollovers[commandID]
	var view seam.ContextRollover
	var start seam.ContextRolloverStart
	var candidate seam.ConversationCoordinate
	var preparing bool
	if ok {
		view, start = record.view, record.start
		preparing = record.preparing
		if view.Successor != nil {
			candidate = *view.Successor
		} else if record.pendingFact != nil && record.pendingFact.View.Successor != nil {
			candidate = *record.pendingFact.View.Successor
		} else {
			candidate = seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), HeadID: seam.NewOpaqueID(), Generation: 1}
		}
	}
	hub.mu.Unlock()
	if !ok {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The rollover intent is unavailable.")
	}
	if preparing {
		return seam.ContextRollover{}, admissionConflict("context_rollover_preparing", "The closeout is still being saved. Retry after it is resolved.")
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(view.Predecessor.ConversationID), string(candidate.ConversationID))
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer lease.Release()
	if err = s.armInboxRolloverClaimFence(ctx, view.Predecessor.ConversationID, commandID); err != nil {
		return view, err
	}
	defer s.releaseInboxRolloverClaimFence(view.Predecessor.ConversationID, commandID, record)
	if view.Phase == "committed" {
		// A retry after a commit whose successor facts did not all land
		// finishes that successor; a finished one is untouched.
		hub.mu.Lock()
		record.settling = true
		pending := record.pendingFact
		hub.mu.Unlock()
		if view.Successor != nil {
			files, err := settledFiles(s.transcriptFiles)
			if err != nil {
				return seam.ContextRollover{}, err
			}
			// The newest saved fact is the link to finish from. When the
			// successor's transcript holds none yet, the fact this process
			// retained for it stands, and is written so a restart still finds
			// the two joined.
			fact := rolloverFact{View: view}
			if pending != nil && pending.View.Successor != nil && pending.View.Successor.ConversationID == view.Successor.ConversationID {
				fact = *pending
			}
			found, err := files.ReadFact(ctx, string(view.Successor.ConversationID), factRollover, &fact)
			if err != nil {
				return seam.ContextRollover{}, err
			}
			if !found {
				if err = files.AppendFact(ctx, string(view.Successor.ConversationID), factRollover, fact); err != nil {
					return seam.ContextRollover{}, err
				}
			}
			done, err := s.completeRolloverSuccessorRecorded(ctx, files, fact, record)
			if err != nil {
				return seam.ContextRollover{}, err
			}
			if len(done) > 0 {
				s.log.Info("conversation.context_rollover.successor_settled", "receipt", true, "module", "conversation",
					"command_id", commandID, "successor_conversation_id", view.Successor.ConversationID, "steps_written", strings.Join(done, ","))
			}
			if err = s.finishRolloverLiveContext(ctx, start, view.Predecessor.ConversationID, view.Successor.ConversationID); err != nil {
				return view, err
			}
		}
		hub.mu.Lock()
		record.settling = false
		record.view.Cause = ""
		view = record.view
		hub.mu.Unlock()
		hub.bumpCatalog(ctx) // the finished successor is listed now
		signalWork(WorkChangeRollover)
		notifyRolloverCommitted(ctx, view)
		return view, nil
	}
	if view.Phase != "handoff_ready" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_missing", "Palace references and bootstrap must be retained before the successor is minted.")
	}
	// A message still being added to the predecessor does not hold the rollover
	// back: queued messages live in memory and only pending ones move. A
	// message whose queue line did not save is refused to its sender, so there
	// is nothing to wait for.
	f := s.flight()
	f.mu.Lock()
	adding := 0
	for _, pending := range f.inboxSubmissions {
		if pending.item.ConversationID == view.Predecessor.ConversationID {
			adding++
		}
	}
	f.mu.Unlock()
	if adding > 0 {
		s.log.Warn("conversation.context_rollover.messages_still_being_added", "module", "conversation", "command_id", commandID,
			"predecessor_conversation_id", view.Predecessor.ConversationID, "messages", adding,
			"effect", "the rollover goes ahead; a message that is only now being queued stays on the old conversation")
	}
	// The rollover fact is the first line of the successor's file: the
	// successor, its model choice and its workspace exist only after it.
	fact, files, err := s.prepareRolloverFact(ctx, commandID, record, view, start, candidate)
	if err != nil {
		s.log.Error("conversation.context_rollover.fact_failed", "module", "conversation", "command_id", commandID,
			"successor_conversation_id", candidate.ConversationID, "cause", err.Error())
		return seam.ContextRollover{}, err
	}
	committed := fact.View
	successor := *committed.Successor
	current := committed.Predecessor
	hub.mu.Lock()
	record.view = committed
	record.settling = true
	record.pendingFact, record.retryPending = nil, false
	view = committed
	hub.bootstraps[successor.ConversationID] = rolloverBootstrap{command: commandID, content: view.Bootstrap, spawnedChild: fact.Authority != nil && fact.Authority.Child != nil}
	hub.catalogRev++
	rev := hub.catalogRev
	hub.mu.Unlock()
	notifyCatalogContext(ctx, rev)
	if _, err = s.completeRolloverSuccessorRecorded(ctx, files, fact, record); err != nil {
		s.log.Error("conversation.context_rollover.successor_incomplete", "module", "conversation", "command_id", commandID,
			"successor_conversation_id", successor.ConversationID, "cause", err.Error())
		return seam.ContextRollover{}, err
	}
	if err = s.finishRolloverLiveContext(ctx, start, current.ConversationID, successor.ConversationID); err != nil {
		return view, err
	}
	hub.mu.Lock()
	hub.catalogRev++ // the successor is a listed conversation only now
	rev = hub.catalogRev
	record.settling = false
	record.view.Cause = ""
	view = record.view
	hub.mu.Unlock()
	notifyCatalogContext(ctx, rev) // the sidebar lists the successor
	signalWork(WorkChangeRollover)
	notifyRolloverCommitted(ctx, view)
	s.log.Info("conversation.context_rollover.committed", "module", "conversation", "command_id", commandID,
		"predecessor_conversation_id", current.ConversationID, "successor_conversation_id", successor.ConversationID, "source_operation_id", start.SourceOperationID)
	return view, nil
}

// finishRolloverLive does the two successor steps that run after the commit:
// the tab's pin and mute, and the move of still-pending inbox items. The pin
// and mute are written to the window's durable state; a moved item's queued
// line in the inbox queue log names the successor, and a restart puts an item
// that did not move on the end of the committed rollover chain
// (inbox_restore_boot.go). A retried commit runs both again; both are
// idempotent.
func (s *Store) finishRolloverLive(start seam.ContextRolloverStart, predecessor, successor seam.OpaqueID) error {
	return s.finishRolloverLiveContext(context.Background(), start, predecessor, successor)
}

func (s *Store) finishRolloverLiveContext(ctx context.Context, start seam.ContextRolloverStart, predecessor, successor seam.OpaqueID) error {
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
	_, err := s.movePendingInbox(ctx, predecessor, successor)
	return err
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
	entry := workspaceEntry{Path: workspace.Path, Revision: workspace.Revision}
	recordRolloverWorkspace(ctx, to, &entry)
	if err = hub.setWorkspace(to, entry); err != nil {
		return err
	}
	recordRolloverWorkspace(ctx, to, nil)
	return nil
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
