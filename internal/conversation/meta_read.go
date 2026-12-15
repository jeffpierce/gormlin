package conversation

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A roster may ask for hundreds of titles. Use open state or the in-memory
// list entry and otherwise read the file's creation facts and tail. A title
// lookup never opens the model's context or expands an old archive.
func readMetaFrom(ctx context.Context, files *TranscriptFiles, id string) (meta ConversationMeta, found bool, err error) {
	if files == nil {
		return meta, false, errors.New("conversation transcript files are not open")
	}
	if err := ctx.Err(); err != nil {
		return meta, false, err
	}
	source := "open"
	defer func() {
		slog.Default().Debug("conversation meta read", "module", string(seam.ModuleConversation), "conversation_id", id,
			"path", source, "found", found, "revision", meta.Revision, "error", err)
	}()
	if files.openState(id) != nil {
		unlock := files.lockConv(id, "read_meta")
		if state := files.openState(id); state != nil {
			defer unlock()
			found, err = readFoldedFact(id, state, factMeta, &meta)
			return meta, found, err
		}
		unlock()
	}
	source = "stat"
	path, transcript, err := files.path(id)
	if err != nil {
		return meta, false, err
	}
	info, err := statTranscript(path)
	if errors.Is(err, os.ErrNotExist) {
		source = "no_transcript"
		return meta, false, nil
	}
	if err != nil {
		return meta, false, err
	}
	if sum := files.savedSummary(id, info); sum != nil && sum.Facts != nil {
		source = "summary"
		facts := sum.Facts
		meta = ConversationMeta{Title: facts.Title, TitleSource: facts.TitleSource, Revision: facts.MetadataRevision, RootID: string(facts.Root)}
		if facts.Parent != nil {
			meta.ParentID = string(*facts.Parent)
		}
		if facts.BranchHead != nil {
			meta.BranchHeadID = string(*facts.BranchHead)
		}
		return meta, true, nil
	}
	source = "head_tail"
	defer files.lockConv(id, "read_meta")()
	state, err := readTranscriptLite(path, id, transcript)
	if err != nil {
		return meta, false, err
	}
	sum := summarizeState(id, state)
	sum.Size, sum.ModTime = info.Size(), info.ModTime().UnixNano()
	b := files.book()
	b.mu.Lock()
	b.entries[id] = sum
	b.mu.Unlock()
	found, err = readFoldedFact(id, state, factMeta, &meta)
	return meta, found, err
}
