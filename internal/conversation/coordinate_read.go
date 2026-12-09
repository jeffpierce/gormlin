package conversation

import (
	"context"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/homes"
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

// loadCoordinateFrom reads the committed head and owner at one catalog cut.
func loadCoordinateFrom(ctx context.Context, files *TranscriptFiles, id string) (string, int64, string, error) {
	if files == nil {
		return "", 0, "", errors.New("conversation transcript files are not open")
	}
	return files.indexedCoordinate(ctx, id, "coordinate")
}

func (f *TranscriptFiles) indexedCoordinate(ctx context.Context, id, caller string) (string, int64, string, error) {
	var head Head
	var owner string
	err := withIndexedFactRead(ctx, f, id, caller, factHead, 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		var err error
		head, owner, err = catalog.coordinate(id)
		return err
	})
	if err == nil && head.HeadID == "" {
		err = &NotFoundError{ConversationID: id}
	}
	return head.HeadID, head.Generation, owner, err
}

// These readers serve the artifact route until the join exposes a ready-only
// pin for optional artifact metadata.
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
