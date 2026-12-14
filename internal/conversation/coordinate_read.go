package conversation

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadCoordinate reads only what a conversation's coordinate needs: the head it
// states and the root fact (owner). It never reads the messages or continuation
// evidence, so the scoped reads that only need the coordinate (frames, notices,
// model choice, inbox, context status) stay cheap however long the conversation
// is.
func loadCoordinate(ctx context.Context, l *homes.Homes, conversationID string) (headID string, generation int64, standingAgentID string, err error) {
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return "", 0, "", err
	}
	return loadCoordinateFrom(ctx, files, conversationID)
}

// loadCoordinateFrom is loadCoordinate over one transcript file set: the active folder, or the archive view.
//
// The transcript is not parsed for this. A commit writes its result line and then the head fact, so
// the coordinate is stated by the file's end, and the root fact by its head. A transcript this
// process already parsed or read (a tab that was opened, a chat listed, a repeated lookup) answers
// from that (coordinate), so a closed chat and a month of archived transcripts cost one stat each
// rather than a parse each.
func loadCoordinateFrom(ctx context.Context, files *TranscriptFiles, conversationID string) (headID string, generation int64, standingAgentID string, err error) {
	if files == nil {
		return "", 0, "", errors.New("conversation transcript files are not open")
	}
	if err := ctx.Err(); err != nil {
		return "", 0, "", err
	}
	head, owner, err := files.coordinate(conversationID)
	if err != nil {
		return "", 0, "", err
	}
	return head.HeadID, head.Generation, owner, nil
}

// coordinate is the conversation's committed head and owner, read under one hold of the
// conversation's lock (which appends and archiving take too, so the answer is the file as it is).
// A transcript this process parsed answers from that state; one it read before answers from the
// coordinate it read then; otherwise the file's two ends are read (readCoordinate) and the answer
// is kept for the next read.
func (f *TranscriptFiles) coordinate(conversationID string) (Head, string, error) {
	unlock := f.lockConv(conversationID, "coordinate")
	defer unlock()
	if state := f.openState(conversationID); state != nil {
		return coordinateFromState(conversationID, state)
	}
	if head, owner, ok := f.heldCoordinateOf(conversationID); ok {
		logCoordinateRead(conversationID, "held", 0, head, 0)
		return head, owner, nil
	}
	started := time.Now()
	head, owner, bytes, source, found, err := f.readCoordinate(conversationID)
	if err != nil {
		return Head{}, "", err
	}
	if !found {
		logCoordinateRead(conversationID, source, bytes, Head{}, time.Since(started))
		return Head{}, "", &NotFoundError{ConversationID: conversationID}
	}
	f.rememberCoordinate(conversationID, head, owner)
	logCoordinateRead(conversationID, source, bytes, head, time.Since(started))
	return head, owner, nil
}

// coordinateFromState is the coordinate a parsed transcript states: its last committed head and
// its root fact's owner, as ReadFact finds them in the read window. The caller holds the transcript
// lock.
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

// logCoordinateRead is the witness of a coordinate read: which transcript, where the answer came
// from, how many bytes it took, and the coordinate it produced. It is DEBUG like the old summary
// hit was, and INFO when the read was big or slow (as a transcript parse is logged), so a month of
// archived chats says once what one of them costs and says nothing after that.
func logCoordinateRead(conversationID, source string, bytes int64, head Head, took time.Duration) {
	level := slog.LevelDebug
	if bytes >= parseLogBytes || took >= parseLogSlow {
		level = slog.LevelInfo
	}
	slog.Default().Log(context.Background(), level, "conversation coordinate read", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "source", source, "bytes", bytes, "head_id", head.HeadID,
		"generation", head.Generation, "elapsed_ms", took.Milliseconds())
}
