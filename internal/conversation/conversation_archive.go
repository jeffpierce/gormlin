package conversation

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveListBound is the most archived conversations one list returns.
const archiveListBound = 1000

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
	if active, _ := activeDispatchFor(ctx, id); active {
		return catalogError(seam.CodeConversationBusy, "turn_running",
			fmt.Sprintf("A reply is running in this conversation, so it cannot be %s. Stop it first.", action))
	}
	if s.liveParentRuns != nil {
		runs, runErr := s.liveParentRuns(ctx, id)
		if runErr != nil {
			return runErr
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
			return catalogError(seam.CodeConversationBusy, "parents_live_run",
				fmt.Sprintf("This conversation started the Jobs run %q (%s)%s, which has not finished, so it cannot be %s. Stop the run or let it finish first.", title, runs[0].State, more, action))
		}
	}
	if items := s.unfinishedWorkOf(ctx, id); len(items) > 0 {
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
	if err = files.moveFromArchive(string(cmd.ConversationID)); err != nil {
		return s.refuseArchive("unarchive", cmd, err)
	}
	hub.bumpCatalog()
	rep := seam.ConversationArchiveReply{ConversationID: cmd.ConversationID, Action: "unarchive", Title: facts.Title, Kind: conversationKind(ctx, facts)}
	s.logArchive("unarchived", cmd, rep)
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
	if !archived {
		if err = s.refuseBusyOrStanding(ctx, cmd.ConversationID, "deleted"); err != nil {
			return s.refuseArchive("delete", cmd, err)
		}
	}
	rep := seam.ConversationArchiveReply{ConversationID: cmd.ConversationID, Action: "delete", Title: facts.Title, Kind: conversationKind(ctx, facts)}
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

// ListArchivedConversations reads transcripts/archive/ now, newest first.
func (s *Store) ListArchivedConversations(ctx context.Context) (seam.ArchivedConversationList, error) {
	out := seam.ArchivedConversationList{Conversations: []seam.ArchivedConversation{}}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	ids, truncated, err := files.archivedIDs(ctx, archiveListBound)
	if err != nil {
		return out, err
	}
	view, err := files.archiveView()
	if err != nil {
		return out, err
	}
	rows := make([]conversationFacts, 0, len(ids))
	for _, id := range ids {
		facts, factErr := conversationFactsFrom(ctx, view, seam.OpaqueID(id))
		if factErr != nil {
			s.log.Warn("conversation: archived transcript not listed", "module", "conversation", "conversation_id", id, "cause", factErr.Error())
			continue
		}
		rows = append(rows, facts)
	}
	sort.Slice(rows, func(i, j int) bool { return newer(rows[i], rows[j]) })
	for _, f := range rows {
		out.Conversations = append(out.Conversations, seam.ArchivedConversation{ConversationID: f.ConversationID,
			StandingAgentID: f.StandingAgentID, Title: f.Title, Kind: conversationKind(ctx, f), Generation: f.Generation,
			CreatedAt: f.CreatedAt.UTC().Format(time.RFC3339Nano)})
	}
	out.Truncated = truncated
	if truncated {
		s.log.Warn("conversation: archived list reached its bound", "effect", "older archived conversations are not listed", "module", "conversation", "bound", archiveListBound)
	}
	s.log.Debug("conversation: archived listed", "module", "conversation", "rows", len(out.Conversations))
	return out, nil
}

var _ seam.ConversationArchiveStore = (*Store)(nil)
