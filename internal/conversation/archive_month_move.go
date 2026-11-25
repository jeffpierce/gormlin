package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Chats archived before month folders existed lie flat in transcripts/archive/. MoveArchiveIntoMonths files each one
// into transcripts/archive/<YYYY-MM>/ (the month of its last activity, read from its saved summary; the file's own
// time when there is none, which for a compressed archive is when it was archived), its summary into that month's
// summaries/ folder. It runs once per start in the background after the chat has painted (cmd/gormlin
// archive_months.go), like the jobs mover (jobfiles archive_month_move.go).
//
// Each chat is moved under its own transcript locks (the ones archive, restore and delete take), never under the
// conversation action lock, and the mover rests between chats. Every step is a rename on one volume that never
// replaces a file already there; a chat whose month folder already holds its file is left flat and named. A start
// that stops half way leaves the rest flat, where every reader still finds it, and the next start finishes.

// ArchiveMonthMoveReport is what one MoveArchiveIntoMonths did.
type ArchiveMonthMoveReport struct {
	Listed, Moved, Gone, Failed int
	Months                      map[string]int
	FailedSample                []string
}

// archiveMoveRest is how long the mover rests after each chat.
const archiveMoveRest = 2 * time.Millisecond

// MoveArchiveIntoMonths files every flat archived chat into its month folder and logs one receipt. Only a failure to
// list the archive folder is returned; a chat's own failure is counted, sampled and left where it is.
func (s *Store) MoveArchiveIntoMonths(ctx context.Context) (ArchiveMonthMoveReport, error) {
	report := ArchiveMonthMoveReport{Months: map[string]int{}}
	started := time.Now()
	files, err := s.archiveFiles()
	if err != nil {
		return report, err
	}
	root := files.archiveRoot()
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return report, fmt.Errorf("list archived transcripts: %w", err)
	}
	for _, entry := range entries {
		plain := archivedPlainName(entry)
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(plain, "gen-"), ".jsonl"))
		if plain == "" || decodeErr != nil || len(raw) == 0 || transcriptFileName(string(raw)) != plain {
			continue
		}
		if strings.HasSuffix(entry.Name(), gzSuffix) && shadowedArchiveCopy(root, plain) {
			continue // the leftover copy of a plain or active one: not a chat of its own
		}
		if err := ctx.Err(); err != nil {
			s.logArchiveMonths(report, started, err)
			return report, err
		}
		report.Listed++
		month, moveErr := s.fileArchivedChat(files, string(raw))
		switch {
		case errors.Is(moveErr, os.ErrNotExist):
			report.Gone++ // restored, deleted or moved meanwhile
		case moveErr != nil:
			report.Failed++
			if len(report.FailedSample) < 5 {
				report.FailedSample = append(report.FailedSample, string(raw)+": "+moveErr.Error())
			}
			s.log.Debug("conversation archive month move: chat left flat", "module", "conversation", "conversation_id", string(raw), "cause", moveErr.Error())
		case month != "":
			report.Moved++
			report.Months[month]++
		}
		time.Sleep(archiveMoveRest)
	}
	s.logArchiveMonths(report, started, nil)
	return report, nil
}

// fileArchivedChat moves one flat archived chat and its summary into its month folder under the chat's locks.
func (s *Store) fileArchivedChat(files *TranscriptFiles, id string) (string, error) {
	defer files.lockCommit(id, "archive_month_move")()
	defer files.lockConv(id, "archive_month_move")()
	root := files.archiveRoot()
	name := transcriptFileName(id)
	var moving []string // what is flat now: the compressed file and/or a plain archive made before compression
	var fileTime time.Time
	for _, candidate := range []string{name + gzSuffix, name} {
		if info, err := os.Stat(filepath.Join(root, candidate)); err == nil {
			moving, fileTime = append(moving, candidate), info.ModTime()
		}
	}
	if len(moving) == 0 {
		return "", os.ErrNotExist
	}
	summaryName := strings.TrimSuffix(name, ".jsonl") + ".json"
	var lastActivity time.Time
	if sum, _, err := readSummaryFile(filepath.Join(root, summaryFolder, summaryName)); err == nil && sum != nil && sum.Facts != nil {
		lastActivity = sum.Facts.UpdatedAt
	}
	month := archiveMonthFor(lastActivity, fileTime)
	monthDir := filepath.Join(root, month)
	if err := os.MkdirAll(monthDir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", month, err)
	}
	for _, file := range moving {
		if _, err := os.Stat(filepath.Join(monthDir, file)); err == nil {
			return "", fmt.Errorf("%s already holds %s; both kept, this one stays flat", month, file)
		}
	}
	for _, file := range moving {
		if err := os.Rename(filepath.Join(root, file), filepath.Join(monthDir, file)); err != nil {
			return "", fmt.Errorf("move %s into %s: %w", file, month, err)
		}
	}
	noteArchivedMonth(root, id, month)
	from, to := filepath.Join(root, summaryFolder, summaryName), filepath.Join(monthDir, summaryFolder, summaryName)
	if _, err := os.Stat(from); err == nil {
		err = os.MkdirAll(filepath.Dir(to), 0o700)
		if err == nil {
			err = os.Rename(from, to)
		}
		if err != nil {
			s.log.Debug("conversation archive month move: summary not moved with its chat", "module", "conversation", "conversation_id", id,
				"cause", err.Error(), "effect", "it is made again from the transcript the next time it is needed; the leftover is removed by the storage sweep")
		}
	}
	files.notePlacementChange()
	return month, nil
}

// logArchiveMonths is the pass's receipt: one INFO line when it listed anything, else DEBUG.
func (s *Store) logArchiveMonths(r ArchiveMonthMoveReport, started time.Time, stopped error) {
	months := make([]string, 0, len(r.Months))
	for month, n := range r.Months {
		months = append(months, fmt.Sprintf("%s=%d", month, n))
	}
	sort.Strings(months)
	args := []any{"module", string(seam.ModuleConversation), "listed", r.Listed, "moved", r.Moved, "months", months, "gone", r.Gone,
		"failed", r.Failed, "failed_sample", r.FailedSample, "elapsed_ms", time.Since(started).Milliseconds()}
	if stopped != nil {
		args = append(args, "stopped", stopped.Error(), "effect", "the rest is filed at the next start")
	}
	if r.Listed == 0 && stopped == nil {
		s.log.Debug("conversation archive filed by month: nothing was flat", args...)
		return
	}
	s.log.Info("conversation archive filed by month", args...)
}
