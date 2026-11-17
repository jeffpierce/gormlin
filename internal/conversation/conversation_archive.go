package conversation

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) archiveFiles() (*TranscriptFiles, error) { return settledFiles(s.transcriptFiles) }

// conversationKind says what an operator would call the conversation.
func conversationKind(ctx context.Context, f conversationFacts) string {
	if spawned, err := spawnedChildConversationIDs(ctx); err == nil {
		if _, ok := spawned[f.ConversationID]; ok {
			return "child"
		}
	}
	if f.Parent != nil {
		return "branch"
	}
	return "conversation"
}

// refuseBusyOrStanding names the failures the operator would see: a turn is
// running in the conversation, or an agent's current conversation is it.
func (s *Store) refuseBusyOrStanding(ctx context.Context, id seam.OpaqueID, action string) error {
	lineage, err := s.archiveWorkLineage(ctx, id)
	if err != nil {
		return fmt.Errorf("cannot %s conversation while its work lineage cannot be checked: %w", action, err)
	}
	for _, owner := range lineage {
		active, err := activeDispatchFor(ctx, owner)
		if err != nil {
			return fmt.Errorf("check active reply for %s: %w", owner, err)
		}
		if active {
			return catalogError(seam.CodeConversationBusy, "turn_running", fmt.Sprintf("A reply is running in this conversation's work lineage, so it cannot be %s. Stop it first.", action))
		}
		if s.liveParentRuns != nil {
			runs, runErr := s.liveParentRuns(ctx, owner)
			if runErr != nil {
				return fmt.Errorf("check unfinished Jobs runs for %s: %w", owner, runErr)
			}
			if len(runs) > 0 {
				more := ""
				if len(runs) > 1 {
					more = fmt.Sprintf(" (and %d more unfinished runs)", len(runs)-1)
				}
				title := runs[0].Title
				if title == "" {
					title = "untitled"
				}
				return catalogError(seam.CodeConversationBusy, "parents_live_run", fmt.Sprintf("This conversation's work lineage started the Jobs run %q (%s)%s, which has not finished, so it cannot be %s. Stop the run or let it finish first.", title, runs[0].State, more, action))
			}
		}
	}
	items, err := s.unfinishedWorkOf(ctx, lineage)
	if err != nil {
		return fmt.Errorf("cannot %s conversation while unfinished work cannot be checked: %w", action, err)
	}
	if len(items) > 0 {
		return catalogError(seam.CodeConversationBusy, "has_unfinished_work", unfinishedWorkRefusal(items, action))
	}
	agents, err := hub.agentsRoutedTo(id)
	if err != nil {
		return err
	}
	if len(agents) > 0 {
		for i, agent := range agents {
			if agents[i], err = s.agentDisplayName(ctx, seam.OpaqueID(agent)); err != nil {
				return err
			}
		}
		names := strings.Join(agents, ", ")
		return catalogError(seam.CodeConversationCurrent, "standing_agent_current",
			fmt.Sprintf("This is the current conversation of %s, so it cannot be %s. Start a new conversation for %s first.", names, action, names))
	}
	return nil
}

func (s *Store) logArchive(past string, cmd seam.ConversationArchiveCommand, rep seam.ConversationArchiveReply, extra ...any) {
	s.log.Info("conversation: "+past, append([]any{"module", "conversation", "receipt", true, "conversation_id", cmd.ConversationID,
		"kind", rep.Kind, "by", cmd.By, "catalog_revision", hub.catalogRevision()}, extra...)...)
}

func (s *Store) refuseArchive(action string, cmd seam.ConversationArchiveCommand, err error) (seam.ConversationArchiveReply, error) {
	// The refusal is returned to the caller, who shows it; it is not a host fault.
	s.log.Info("conversation: "+action+" refused", "module", "conversation", "receipt", true, "conversation_id", cmd.ConversationID,
		"by", cmd.By, "cause", err.Error())
	return seam.ConversationArchiveReply{}, err
}

// ArchiveConversation moves the transcript into transcripts/archive/ and drops
// the conversation from every in-process index at once.
func (s *Store) ArchiveConversation(ctx context.Context, cmd seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	hub.action.Lock()
	defer hub.action.Unlock()
	files, err := s.archiveFiles()
	if err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	facts, err := conversationFactsFrom(ctx, files, cmd.ConversationID)
	if err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	if err = s.refuseBusyOrStanding(ctx, cmd.ConversationID, "archived"); err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	rep := seam.ConversationArchiveReply{ConversationID: cmd.ConversationID, Action: "archive", Title: facts.Title, Kind: conversationKind(ctx, facts)}
	release, err := acquireChoiceTransaction(ctx, cmd.ConversationID)
	if err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	defer release()
	releaseInbox, err := s.lockArchiveInbox(ctx, cmd.ConversationID, "archive")
	if err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	defer releaseInbox()
	if childCreationPending(s.homes, cmd.ConversationID) {
		return s.refuseArchive("archive", cmd, catalogError(seam.CodeConversationBusy, "child_creation_pending", "This child conversation is still being created or reconciled. Retry after its assignment is saved."))
	}
	if err = files.moveToArchive(string(cmd.ConversationID)); err != nil {
		return s.refuseArchive("archive", cmd, err)
	}
	dropped, err := dropConversationState(cmd.ConversationID, false)
	s.logArchive("archived", cmd, rep, "tabs_removed", dropped.tabs, "attachments_closed", dropped.attachments, "frames_dropped", dropped.frames, "memory_dropped", dropped.memory)
	if err != nil {
		return s.refuseArchive("archive", cmd, fmt.Errorf("archived, but the saved tabs could not be updated: %w", err))
	}
	return rep, nil
}

// UnarchiveConversation moves the transcript back; the catalog lists it again.
func (s *Store) UnarchiveConversation(ctx context.Context, cmd seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	hub.action.Lock()
	defer hub.action.Unlock()
	files, err := s.archiveFiles()
	if err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	view, err := files.archiveView()
	if err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	facts, err := conversationFactsFrom(ctx, view, cmd.ConversationID)
	if err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	// Match archive/delete placement ordering: the action lock is acquired
	// first, then the exact conversation's lifecycle lease. Release the lease
	// as soon as the move completes, before publishing the catalog change.
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(cmd.ConversationID))
	if err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	err = func() error {
		defer lease.Release()
		return files.moveFromArchive(string(cmd.ConversationID))
	}()
	if err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	hub.bumpCatalog()
	rep := seam.ConversationArchiveReply{ConversationID: cmd.ConversationID, Action: "unarchive", Title: facts.Title, Kind: conversationKind(ctx, facts)}
	s.logArchive("unarchived", cmd, rep)
	signalWork(WorkChangeUnarchive)
	return rep, nil
}

// DeleteConversation removes the transcript file whether active or archived.
func (s *Store) DeleteConversation(ctx context.Context, cmd seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	hub.action.Lock()
	defer hub.action.Unlock()
	files, err := s.archiveFiles()
	if err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	archived := false
	facts, err := conversationFactsFrom(ctx, files, cmd.ConversationID)
	if err != nil {
		view, viewErr := files.archiveView()
		if viewErr != nil {
			return s.refuseArchive("delete", cmd, viewErr)
		}
		archived = true
		if facts, viewErr = conversationFactsFrom(ctx, view, cmd.ConversationID); viewErr != nil {
			return s.refuseArchive("delete", cmd, viewErr)
		}
	}
	if err = s.refuseBusyOrStanding(ctx, cmd.ConversationID, "deleted"); err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	rep := seam.ConversationArchiveReply{ConversationID: cmd.ConversationID, Action: "delete", Title: facts.Title, Kind: conversationKind(ctx, facts)}
	release, err := acquireChoiceTransaction(ctx, cmd.ConversationID)
	if err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	defer release()
	releaseInbox, err := s.lockArchiveInbox(ctx, cmd.ConversationID, "delete")
	if err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	defer releaseInbox()
	if childCreationPending(s.homes, cmd.ConversationID) {
		return s.refuseArchive("delete", cmd, catalogError(seam.CodeConversationBusy, "child_creation_pending", "This child conversation is still being created or reconciled. Retry after its assignment is saved."))
	}
	if err = s.refuseRetainedChildSourceDeletion(ctx, cmd.ConversationID); err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	if _, err = files.removeTranscript(string(cmd.ConversationID)); err != nil {
		return s.refuseArchive("delete", cmd, err)
	}
	dropped, err := dropConversationState(cmd.ConversationID, true)
	s.logArchive("deleted", cmd, rep, "was_archived", archived, "tabs_removed", dropped.tabs, "frames_dropped", dropped.frames, "memory_dropped", dropped.memory)
	if err != nil {
		return s.refuseArchive("delete", cmd, fmt.Errorf("deleted, but the saved tabs could not be updated: %w", err))
	}
	return rep, nil
}

// ListArchivedConversations returns the first archive page.
func (s *Store) ListArchivedConversations(ctx context.Context) (seam.ArchivedConversationList, error) {
	return s.ListArchivedConversationPage(ctx, "")
}

var _ seam.ConversationArchiveStore = (*Store)(nil)
