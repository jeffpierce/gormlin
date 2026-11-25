package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RemoveLeftoverArchiveSummaries removes the saved summaries in transcripts/archive/[<YYYY-MM>/]summaries/ whose archived
// transcript is gone: a person deleted the gen-<hex>.jsonl.gz by hand (ruling gormlin:198), and nothing else would
// ever remove its summary. The storage sweep calls it on every pass. Each candidate is checked again under the
// conversation's transcript lock, which restore and delete hold while they move or remove the transcript and its
// summary, so a summary in the middle of a move is never taken. It says how many it removed; one INFO line names
// them when there were any. A summary that cannot be removed is logged and tried again next pass.
func (s *Store) RemoveLeftoverArchiveSummaries(ctx context.Context) (int, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return 0, err
	}
	var removed []string
	defer func() {
		if len(removed) > 0 {
			sample := removed
			if len(sample) > 5 {
				sample = sample[:5]
			}
			s.log.Info("conversation: leftover summaries of deleted archived chats removed", "module", "conversation", "removed", len(removed),
				"sample", sample, "cause", "no archived transcript beside them (deleted by hand or from Admin)", "effect", "nothing reads them")
		}
	}()
	for _, archiveDir := range archiveDirs(files.archiveRoot()) { // the flat archive folder and each month folder
		dir := filepath.Join(archiveDir, summaryFolder)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return len(removed), fmt.Errorf("list archived transcript summaries: %w", err)
		}
		if err := s.removeLeftoversIn(ctx, files, archiveDir, entries, &removed); err != nil {
			return len(removed), err
		}
	}
	return len(removed), nil
}

// removeLeftoversIn removes the leftover summaries among one archive folder's summaries/ entries.
func (s *Store) removeLeftoversIn(ctx context.Context, files *TranscriptFiles, archiveRoot string, entries []os.DirEntry, removed *[]string) error {
	dir := filepath.Join(archiveRoot, summaryFolder)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		transcript := strings.TrimSuffix(name, ".json") + ".jsonl"
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(transcript, "gen-"), ".jsonl"))
		if decodeErr != nil || len(raw) == 0 || transcriptFileName(string(raw)) != transcript {
			continue // not a name this store writes
		}
		plain, gz, formErr := archivedForms(filepath.Join(archiveRoot, transcript))
		if formErr != nil {
			s.log.Debug("conversation: archived summary kept, its transcript could not be checked", "module", "conversation", "path", name, "cause", formErr.Error())
			continue // a stat error is not a reason to remove anything
		}
		if plain || gz {
			continue
		}
		if removeLeftoverSummary(files, archiveRoot, string(raw), filepath.Join(dir, name), transcript, s) {
			*removed = append(*removed, name)
		}
	}
	return nil
}

// removeLeftoverSummary removes one summary under its conversation's transcript lock after checking again that the
// archived transcript is still absent. It reports whether the file was removed.
func removeLeftoverSummary(files *TranscriptFiles, archiveRoot, id, summary, transcript string, s *Store) bool {
	defer files.lockConv(id, "leftover_summary")()
	if plain, gz, err := archivedForms(filepath.Join(archiveRoot, transcript)); err != nil || plain || gz {
		return false
	}
	b := summaryBookFor(archiveRootOf(archiveRoot)) // one book for the archive, its month folders included
	b.mu.Lock()
	b.gen[id]++
	delete(b.entries, id)
	delete(b.dirty, id)
	b.mu.Unlock()
	if err := os.Remove(summary); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Info("conversation: leftover summary of a deleted archived chat not removed", "module", "conversation", "conversation_id", id,
			"path", summary, "cause", err.Error(), "effect", "left in place; nothing reads it; the next storage sweep tries again")
		return false
	}
	s.log.Debug("conversation: leftover summary of a deleted archived chat removed", "module", "conversation", "conversation_id", id, "path", summary)
	return true
}
