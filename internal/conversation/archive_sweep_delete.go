package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Why DeleteArchivedForStorageSweep refuses; each is a plain fact about the archived file as it is when asked.
var (
	ErrTranscriptNotArchived       = errors.New("the conversation is not archived")
	ErrTranscriptArchiveAgeUnknown = errors.New("the archived transcript has no recorded archive time (it was archived before archives were compressed)")
	ErrTranscriptArchivedRecently  = errors.New("the transcript was archived more recently than the delete age")
)

// ArchivedTranscript is one archived conversation and when it was archived.
type ArchivedTranscript struct {
	ConversationID seam.OpaqueID
	// ArchivedAt is the modification time of its compressed archive file. The archive path writes that file once,
	// at the moment it archives, and nothing writes to it afterwards, so it is when the conversation was archived
	// (to within the length of its compression). Zero for an archive made before compression: a plain file keeps
	// the time of the transcript's last append, which says nothing about when it was archived.
	ArchivedAt time.Time
}

// ArchivedTranscripts lists the archived conversations by file name and time only; nothing is opened. It reads the
// archive folder and each of its month folders (transcript_archive_months.go); a folder that is gone lists nothing.
func (s *Store) ArchivedTranscripts(ctx context.Context) ([]ArchivedTranscript, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return nil, err
	}
	var out []ArchivedTranscript
	for _, dir := range archiveDirs(files.archiveRoot()) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list archived transcripts: %w", err)
		}
		if out, err = appendArchivedTranscripts(ctx, out, dir, entries); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// appendArchivedTranscripts adds the archived transcripts among one archive folder's entries to out.
func appendArchivedTranscripts(ctx context.Context, out []ArchivedTranscript, dir string, entries []os.DirEntry) ([]ArchivedTranscript, error) {
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") {
			continue
		}
		plain, compressed := strings.TrimSuffix(name, gzSuffix), strings.HasSuffix(name, gzSuffix)
		if !strings.HasSuffix(plain, ".jsonl") || (compressed && shadowedArchiveCopy(dir, plain)) || (!compressed && shadowedMonthlyArchive(dir, plain)) {
			continue
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(plain, "gen-"), ".jsonl"))
		if decodeErr != nil || len(raw) == 0 {
			continue
		}
		row := ArchivedTranscript{ConversationID: seam.OpaqueID(raw)}
		if info, infoErr := entry.Info(); compressed && infoErr == nil {
			row.ArchivedAt = info.ModTime()
		}
		out = append(out, row)
	}
	return out, nil
}

// DeleteArchivedForStorageSweep deletes an archived conversation for the storage sweep. It removes the
// transcript only if the conversation is archived right now and was archived before archivedBefore, with the
// checks every delete makes (a child run that still reads it as a source refuses). An active conversation, one
// with no recorded archive time, and one archived more recently come back as ErrTranscriptNotArchived,
// ErrTranscriptArchiveAgeUnknown and ErrTranscriptArchivedRecently, and nothing is removed. It returns the
// size of the compressed file it removed.
//
// hub.action is tried, never waited for (a person's own archive, delete or route change goes first; the error is
// then errCatalogActionBusy and the next pass tries again), and nothing is read or parsed while it is held: the
// archived file's age, the lineage and the child-source check are made before it, and under it the file is only
// compared with what was checked (same size and time, so it was not restored and archived again) and removed.
func (s *Store) DeleteArchivedForStorageSweep(ctx context.Context, id seam.OpaqueID, archivedBefore time.Time) (int64, error) {
	cmd := seam.ConversationArchiveCommand{ConversationID: id, By: StorageSweepActor}
	files, err := s.archiveFiles()
	if err != nil {
		return 0, err
	}
	checked, err := archivedFileAt(files, id, archivedBefore)
	if err != nil {
		return 0, err
	}
	lineage, err := s.archiveWorkLineage(ctx, id)
	if err != nil {
		return 0, err
	}
	if err = s.refuseRetainedChildSourceDeletion(ctx, id); err != nil {
		return 0, err
	}
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	defer s.returnDAGNotices(ctx) // after hub.action is released
	if !hub.action.TryLock() {
		s.log.Info("conversation: delete by the storage sweep skipped", "module", "conversation", "conversation_id", id, "by", cmd.By,
			"decision", "skip_in_use", "cause", "catalog_action_busy", "effect", "left in place; the next pass tries again")
		return 0, ErrCatalogActionBusy
	}
	defer hub.action.Unlock()
	now, err := archivedFileAt(files, id, archivedBefore)
	if err != nil {
		return 0, err
	}
	if now.Size() != checked.Size() || !now.ModTime().Equal(checked.ModTime()) {
		return 0, fmt.Errorf("%w: the archived file changed while it was checked", ErrTranscriptNotArchived)
	}
	if agents, routeErr := hub.agentsRoutedTo(id); routeErr != nil || len(agents) > 0 {
		if routeErr != nil {
			return 0, fmt.Errorf("read agent routes: %w", routeErr)
		}
		return 0, &ArchiveBusyError{ConversationID: id, Reasons: []string{"agent_main"}} // an agent still routes to it: a person decides
	}
	release, err := acquireChoiceTransaction(ctx, id)
	if err != nil {
		return 0, err
	}
	defer release()
	releaseLease, err := s.lockArchiveLineage(ctx, id, lineage, "delete")
	if errors.Is(err, errLineageStillWriting) {
		return 0, fmt.Errorf("conversation %s has work writing into it again; tried again next pass", id)
	}
	if err != nil {
		return 0, err
	}
	defer releaseLease()
	if _, err = files.removeTranscript(string(id)); err != nil {
		return 0, err
	}
	dropped, err := dropConversationState(id, true)
	s.conversationEnded(id)
	hub.bumpCatalog(ctx)
	s.logArchive("deleted", cmd, seam.ConversationArchiveReply{ConversationID: id, Action: "delete"}, "was_archived", true, "archived_at", now.ModTime().Format(time.RFC3339),
		"bytes_freed", now.Size(), "tabs_removed", dropped.tabs, "frames_dropped", dropped.frames, "memory_dropped", dropped.memory)
	if err != nil {
		return now.Size(), fmt.Errorf("deleted, but its saved state could not be cleaned: %w", err)
	}
	return now.Size(), nil
}

// ErrCatalogActionBusy is why the storage sweep did not touch a conversation: another catalog action held
// hub.action at that moment. Nothing was changed.
var ErrCatalogActionBusy = errors.New("another conversation action is running; the sweep gives way to it")

// archivedFileAt is the compressed archive file of id when the conversation is archived, was archived before
// archivedBefore, and has a recorded archive time (a plain archive made before compression has none).
func archivedFileAt(files *TranscriptFiles, id seam.OpaqueID, archivedBefore time.Time) (os.FileInfo, error) {
	archive, err := files.archivePath(string(id))
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(archive); statErr == nil {
		return nil, fmt.Errorf("%w (a plain archive: %v)", ErrTranscriptArchiveAgeUnknown, archive)
	}
	info, statErr := os.Stat(archive + gzSuffix)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		return nil, ErrTranscriptNotArchived
	case statErr != nil:
		return nil, fmt.Errorf("%w: %v", ErrTranscriptArchiveAgeUnknown, statErr)
	case !info.ModTime().Before(archivedBefore):
		return nil, fmt.Errorf("%w (archived %s)", ErrTranscriptArchivedRecently, info.ModTime().Format(time.RFC3339))
	}
	if active, _, pathErr := files.path(string(id)); pathErr == nil {
		if _, statErr := os.Stat(active); statErr == nil {
			return nil, fmt.Errorf("%w: an active transcript exists", ErrTranscriptNotArchived)
		}
	}
	return info, nil
}
