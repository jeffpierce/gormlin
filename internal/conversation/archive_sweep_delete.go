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

// ArchivedTranscripts lists the archived conversations by file name and time only; nothing is opened.
func (s *Store) ArchivedTranscripts(ctx context.Context) ([]ArchivedTranscript, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(files.archiveRoot())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list archived transcripts: %w", err)
	}
	var out []ArchivedTranscript
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") {
			continue
		}
		plain, compressed := strings.TrimSuffix(name, gzSuffix), strings.HasSuffix(name, gzSuffix)
		if !strings.HasSuffix(plain, ".jsonl") || (compressed && shadowedArchiveCopy(files.archiveRoot(), plain)) {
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

// DeleteArchivedForStorageSweep deletes an archived conversation for the storage sweep, never waiting. It
// removes the transcript only if the conversation is archived right now and was archived before archivedBefore,
// decided under hub.action, the conversation's choice shard and its lineage lease, together with the checks
// every delete makes (a child run that still reads it as a source refuses). An active conversation, one with
// no recorded archive time, and one archived more recently come back as ErrTranscriptNotArchived,
// ErrTranscriptArchiveAgeUnknown and ErrTranscriptArchivedRecently, and nothing is removed.
func (s *Store) DeleteArchivedForStorageSweep(ctx context.Context, id seam.OpaqueID, archivedBefore time.Time) error {
	cmd := seam.ConversationArchiveCommand{ConversationID: id, By: StorageSweepActor}
	lineage, err := s.archiveWorkLineage(ctx, id)
	if err != nil {
		return err
	}
	gate := func(files *TranscriptFiles, archived bool) error {
		if !archived {
			return ErrTranscriptNotArchived
		}
		archive, pathErr := files.archivePath(string(id))
		if pathErr != nil {
			return pathErr
		}
		info, statErr := os.Stat(archive + gzSuffix)
		switch {
		case statErr != nil:
			return fmt.Errorf("%w: %v", ErrTranscriptArchiveAgeUnknown, statErr)
		case !info.ModTime().Before(archivedBefore):
			return fmt.Errorf("%w (archived %s)", ErrTranscriptArchivedRecently, info.ModTime().Format(time.RFC3339))
		}
		return nil
	}
	if _, err = s.deleteQuietGated(ctx, cmd, lineage, gate); errors.Is(err, errLineageStillWriting) {
		return fmt.Errorf("conversation %s has work writing into it again; tried again next pass", id)
	}
	return err
}
