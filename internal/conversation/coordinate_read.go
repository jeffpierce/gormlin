package conversation

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadCoordinate reads only what a conversation's coordinate needs: the head fact and the
// root fact (owner). It never reads the messages or continuation evidence, so the
// scoped reads that only need the coordinate (frames, notices, model choice, inbox, context
// status) stay cheap however long the conversation is.
func loadCoordinate(ctx context.Context, l *homes.Homes, conversationID string) (headID string, generation int64, standingAgentID string, err error) {
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return "", 0, "", err
	}
	return loadCoordinateFrom(ctx, files, conversationID)
}

// loadCoordinateFrom is loadCoordinate over one transcript file set: the active folder, or the archive view.
//
// A conversation this process has not parsed is answered from its saved summary
// when the summary still describes the transcript file (same size and time): a
// tab that is listed or resumed but not opened costs one stat and one small
// file, never a parse of a transcript that can be tens of megabytes. Otherwise
// the transcript is parsed (logged as 'conversation transcript parsed' with
// reason coordinate) and the summary is saved again so the next read does not
// parse.
func loadCoordinateFrom(ctx context.Context, files *TranscriptFiles, conversationID string) (headID string, generation int64, standingAgentID string, err error) {
	if files == nil {
		return "", 0, "", errors.New("conversation transcript files are not open")
	}
	if err := ctx.Err(); err != nil {
		return "", 0, "", err
	}
	if head, owner, ok := files.summaryCoordinate(conversationID); ok {
		slog.Default().Debug("conversation coordinate read from summary", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "head_id", head.HeadID, "generation", head.Generation)
		return head.HeadID, head.Generation, owner, nil
	}
	wasOpen := files.openState(conversationID) != nil
	head, owner, err := files.parsedCoordinate(conversationID)
	if err != nil {
		return "", 0, "", err
	}
	if !wasOpen {
		files.refreshSummary(conversationID, "coordinate_parsed")
	}
	return head.HeadID, head.Generation, owner, nil
}

// parsedCoordinate is the head and owner from the parsed transcript, read under
// one hold of the conversation's lock.
func (f *TranscriptFiles) parsedCoordinate(conversationID string) (Head, string, error) {
	defer f.lockConv(conversationID, "coordinate")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return Head{}, "", err
	}
	return coordinateFromState(conversationID, state)
}

func coordinateFromState(conversationID string, state *transcriptFileState) (Head, string, error) {
	var head Head
	found, err := readStateFact(conversationID, state, factHead, &head)
	if err != nil {
		return Head{}, "", err
	}
	if !found {
		return Head{}, "", &NotFoundError{ConversationID: conversationID}
	}
	var root ConversationRoot
	if _, err := readStateFact(conversationID, state, factRoot, &root); err != nil {
		return Head{}, "", err
	}
	return head, root.StandingAgentID, nil
}

// summaryCoordinate is the conversation's committed head and owner from its
// summary, when this process has not parsed the transcript and a summary that
// states both describes the file as it is now. It never builds a summary (that
// is a parse); ok is false whenever the parse must answer.
func (f *TranscriptFiles) summaryCoordinate(conversationID string) (head Head, owner string, ok bool) {
	if f.openState(conversationID) != nil {
		return Head{}, "", false
	}
	path, _, err := f.path(conversationID)
	if err != nil {
		return Head{}, "", false
	}
	info, err := statTranscript(path)
	if err != nil {
		return Head{}, "", false
	}
	sum := f.savedSummary(conversationID, info)
	if sum == nil || sum.Unreadable != "" || sum.Head == nil || !sum.Root || sum.Owner == nil {
		return Head{}, "", false
	}
	return *sum.Head, *sum.Owner, true
}

// savedSummary is the summary held in memory or saved on disk for id when it
// describes the transcript as info does, else nil. Unlike summaryOf it never
// makes one from the transcript.
func (f *TranscriptFiles) savedSummary(id string, info os.FileInfo) *transcriptSummary {
	b := f.book()
	b.mu.Lock()
	held, gen := b.entries[id], b.gen[id]
	b.mu.Unlock()
	if held.describes(info) {
		return held
	}
	file, err := f.summaryPath(id)
	if err != nil {
		return nil
	}
	saved, missing, err := readSummaryFile(file)
	if missing || err != nil || !saved.describes(info) {
		return nil
	}
	b.mu.Lock()
	if b.gen[id] == gen && b.entries[id] == held {
		b.entries[id] = saved // keep it so the next read does not open the file
	}
	b.mu.Unlock()
	return saved
}

// refreshSummary makes the summary of a transcript this process holds parsed
// from that parsed state and saves it. A coordinate read that had to parse
// uses it so that the transcript's summary now states its owner.
func (f *TranscriptFiles) refreshSummary(conversationID, reason string) {
	unlock := f.lockConv(conversationID, "summary_refresh")
	refreshed := false
	if state := f.openState(conversationID); state != nil {
		if path, _, err := f.path(conversationID); err == nil {
			f.noteAppendedLocked(conversationID, path, state)
			refreshed = true
		}
	}
	unlock()
	if refreshed {
		slog.Default().Info("conversation transcript summary refreshed", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "reason", reason)
		f.saveSummary(conversationID)
	}
}
