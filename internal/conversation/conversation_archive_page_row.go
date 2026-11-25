package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unreadableArchiveRows remembers, per archived conversation, the cause last logged at INFO for leaving it out of
// the archived list, so a list read on every open says it once per chat and cause, not on every read.
var unreadableArchiveRows sync.Map // conversation id -> cause

// archivedRowFacts reads one archived chat's list facts under that chat's own transcript lock in the active
// files: archive, restore and delete take the same lock to move or remove the archived file, so the file is not
// read while it moves and no other chat waits. ok is false when the chat cannot be listed; the list goes on
// without it. A chat whose file is gone now (deleted by hand or meanwhile, ruling gormlin:198) is a DEBUG line;
// one whose file is there but cannot be read (half copied, damaged) is an INFO line once per chat and cause.
func (s *Store) archivedRowFacts(ctx context.Context, files, view *TranscriptFiles, id string) (conversationFacts, bool) {
	facts, err := func() (conversationFacts, error) {
		defer files.lockConv(id, "archive_list")()
		return conversationFactsFrom(ctx, view, seam.OpaqueID(id))
	}()
	if err == nil {
		unreadableArchiveRows.Delete(id)
		return facts, true
	}
	if ctx.Err() != nil {
		return conversationFacts{}, false // the caller returns the cancellation
	}
	cause := err.Error()
	if archived, pathErr := files.archivePath(id); pathErr == nil {
		if plain, gz, formErr := archivedForms(archived); formErr == nil && !plain && !gz {
			s.log.Debug("conversation: archived chat left out of the archived list, its file is gone", "module", "conversation",
				"conversation_id", id, "cause", cause, "effect", "not listed")
			return conversationFacts{}, false
		}
	}
	if prior, seen := unreadableArchiveRows.Swap(id, cause); seen && prior == cause {
		s.log.Debug("conversation: archived chat still unreadable, left out of the archived list", "module", "conversation",
			"conversation_id", id, "cause", cause)
		return conversationFacts{}, false
	}
	s.log.Info("conversation: archived chat left out of the archived list, it cannot be read", "module", "conversation",
		"conversation_id", id, "cause", cause,
		"effect", "every other archived chat is listed; this one is listed again once its file reads (delete it by hand if it is not wanted)")
	return conversationFacts{}, false
}
