package conversation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArchiveCandidates lists the active conversations whose transcript was last appended to before idleBefore
// (every one when idleBefore is the zero time), oldest first, each with the reasons it must not be archived.
// It reads the transcript folder listing and the saved transcript summaries; no transcript is parsed.
func (s *Store) ArchiveCandidates(ctx context.Context, idleBefore time.Time) ([]ArchiveCandidate, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return nil, err
	}
	listed, err := files.listTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	var idle []ArchiveCandidate
	for _, t := range listed {
		if t.info == nil || (!idleBefore.IsZero() && !t.info.ModTime().Before(idleBefore)) {
			continue
		}
		idle = append(idle, ArchiveCandidate{ConversationID: seam.OpaqueID(t.id), LastAppend: t.info.ModTime(), Bytes: t.info.Size()})
	}
	if len(idle) == 0 {
		return nil, nil
	}
	open, err := openConversations()
	if err != nil {
		return nil, fmt.Errorf("read open tabs: %w", err)
	}
	work, err := s.unfinishedWork()
	if err != nil {
		return nil, err
	}
	summaries, err := files.summaries(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*transcriptSummary, len(summaries))
	for _, entry := range summaries {
		byID[entry.id] = entry.sum
	}
	for i := range idle {
		if idle[i], err = s.archiveCandidate(ctx, idle[i], byID[string(idle[i].ConversationID)], open, work); err != nil {
			return nil, fmt.Errorf("check conversation %s: %w", idle[i].ConversationID, err)
		}
	}
	sort.SliceStable(idle, func(i, j int) bool { return idle[i].LastAppend.Before(idle[j].LastAppend) })
	return idle, nil
}

// ArchiveForStorageSweep archives one conversation for the storage sweep, through the same path as the
// operator's archive, never waiting: a conversation that is in use is refused with *ArchiveBusyError and
// left alone. The checks run again here because the list may be minutes old.
func (s *Store) ArchiveForStorageSweep(ctx context.Context, id seam.OpaqueID) (StorageArchiveResult, error) {
	cmd := seam.ConversationArchiveCommand{ConversationID: id, By: StorageSweepActor}
	files, err := s.archiveFiles()
	if err != nil {
		return StorageArchiveResult{}, err
	}
	facts, archived, err := s.archiveTarget(ctx, files, id)
	if err != nil {
		return StorageArchiveResult{}, err
	}
	if archived {
		return StorageArchiveResult{}, nil
	}
	info, err := statTranscript(filepathOf(files, id))
	if err != nil {
		return StorageArchiveResult{}, fmt.Errorf("read transcript of conversation %s: %w", id, err)
	}
	open, err := openConversations()
	if err != nil {
		return StorageArchiveResult{}, fmt.Errorf("read open tabs: %w", err)
	}
	work, err := s.unfinishedWork()
	if err != nil {
		return StorageArchiveResult{}, err
	}
	sum := files.savedSummary(string(id), info)
	candidate, err := s.archiveCandidate(ctx, ArchiveCandidate{ConversationID: id, LastAppend: info.ModTime(), Bytes: info.Size()}, sum, open, work)
	if err != nil {
		return StorageArchiveResult{}, err
	}
	if reasons := candidate.BusyReasons(); len(reasons) > 0 {
		s.log.Info("conversation: archive by the storage sweep skipped", "module", "conversation", "conversation_id", id, "by", StorageSweepActor,
			"decision", "skip_in_use", "cause", strings.Join(reasons, ","), "title", facts.Title)
		return StorageArchiveResult{}, &ArchiveBusyError{ConversationID: id, Reasons: reasons}
	}
	lineage, err := s.archiveWorkLineage(ctx, id)
	if err != nil {
		return StorageArchiveResult{}, err
	}
	var sizes archiveSizes
	if _, err = s.archiveQuietSized(ctx, cmd, lineage, &sizes); err != nil {
		if errors.Is(err, errLineageStillWriting) {
			return StorageArchiveResult{}, &ArchiveBusyError{ConversationID: id, Reasons: []string{"running"}}
		}
		return StorageArchiveResult{}, err
	}
	return StorageArchiveResult{OriginalBytes: sizes.original, CompressedBytes: sizes.compressed}, nil
}

func filepathOf(files *TranscriptFiles, id seam.OpaqueID) string {
	path, _, _ := files.path(string(id))
	return path
}
