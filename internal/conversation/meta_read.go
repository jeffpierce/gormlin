package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readMetaFrom is a conversation's last meta fact (title, title source,
// revision, root, parent, branch head) over one transcript file set, read the
// way loadCoordinateFrom reads the coordinate (coordinate_read.go).
//
// A conversation the parse cache does not hold is answered from its saved
// summary when the summary still describes the transcript file (same size and
// time) and states the conversation's list facts: those carry every field of
// the meta fact, decoded from the same line ReadFact would decode
// (factsOfState). The Board's Child agents roster reads this for every child
// on every page, so a roster over hundreds of children costs one stat and one
// small file per row, not a parse of every child's transcript.
//
// Otherwise the latest meta fact is read from transcript chunks. This leaves
// the parse cache empty while still finding the current value in a cold file.
func readMetaFrom(ctx context.Context, files *TranscriptFiles, conversationID string) (ConversationMeta, bool, error) {
	if files == nil {
		return ConversationMeta{}, false, errors.New("conversation transcript files are not open")
	}
	if err := ctx.Err(); err != nil {
		return ConversationMeta{}, false, err
	}
	meta, unused := files.summaryMeta(conversationID)
	if unused == "" {
		slog.Default().Debug("conversation meta read", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "path", "summary", "revision", meta.Revision)
		return meta, true, nil
	}
	return files.tailMeta(ctx, conversationID, unused)
}

// summaryMeta is the meta fact from the conversation's saved summary. unused
// is empty when the summary answered, else why it could not: open (the parse
// cache holds the transcript, which answers without a scan), no_transcript,
// summary_missing_or_stale, transcript_unreadable or summary_no_facts (the
// transcript states no complete conversation; the tail scan says what it has).
func (f *TranscriptFiles) summaryMeta(conversationID string) (ConversationMeta, string) {
	if f.openState(conversationID) != nil {
		return ConversationMeta{}, "open"
	}
	path, _, err := f.path(conversationID)
	if err != nil {
		return ConversationMeta{}, "no_transcript"
	}
	info, err := statTranscript(path)
	if err != nil {
		return ConversationMeta{}, "no_transcript"
	}
	sum := f.savedSummary(conversationID, info)
	switch {
	case sum == nil:
		return ConversationMeta{}, "summary_missing_or_stale"
	case sum.Unreadable != "":
		return ConversationMeta{}, "transcript_unreadable"
	case sum.Facts == nil || sum.FactsErr != nil:
		return ConversationMeta{}, "summary_no_facts"
	}
	facts := sum.Facts
	meta := ConversationMeta{Title: facts.Title, TitleSource: facts.TitleSource, Revision: facts.MetadataRevision, RootID: string(facts.Root)}
	if facts.Parent != nil {
		meta.ParentID = string(*facts.Parent)
	}
	if facts.BranchHead != nil {
		meta.BranchHeadID = string(*facts.BranchHead)
	}
	return meta, ""
}

// tailMeta reads the current meta fact from newest transcript chunks, unless
// the parsed cache already holds the state.
func (f *TranscriptFiles) tailMeta(ctx context.Context, conversationID, unused string) (ConversationMeta, bool, error) {
	unlock := f.lockConv(conversationID, "read_meta")
	if state := f.openState(conversationID); state != nil {
		var meta ConversationMeta
		found, err := readFoldedFact(conversationID, state, factMeta, &meta)
		unlock()
		slog.Default().Debug("conversation meta read", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "path", "open", "summary_unused", unused, "found", found, "revision", meta.Revision)
		return meta, found, err
	}
	unlock()
	raw, found, err := f.latestFact(ctx, conversationID, factMeta)
	var meta ConversationMeta
	if err == nil && found {
		err = json.Unmarshal(raw, &meta)
	}
	slog.Default().Debug("conversation meta read", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "path", "tail", "summary_unused", unused, "found", found, "revision", meta.Revision)
	return meta, found, err
}
