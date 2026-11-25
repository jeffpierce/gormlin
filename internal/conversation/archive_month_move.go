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
// into transcripts/archive/<YYYY-MM>/ (the month of its last activity, or the archive time when unknown),
// its summary into that month's summaries/ folder. It runs once per start in the background (cmd/gormlin
// archive_months.go), like the jobs mover (jobfiles archive_month_move.go).
//
// Each chat is moved under its own transcript locks (the ones archive, restore and delete take), never under the
// conversation action lock, and the mover rests between chats. Every step is a rename on one volume that never
// replaces a file already there; a chat whose month folder already holds its file is left flat and named. A start
// that stops half way leaves the rest flat, where every reader still finds it, and the next start finishes.

// ArchiveMonthMoveReport is what one MoveArchiveIntoMonths did.
type ArchiveMonthMoveReport struct {
	Listed, Moved, AlreadyMonthly, Gone, Failed int
	Months                                      map[string]int
	FailedSample                                []string
}

// archiveMoveRest is how long the mover rests after each chat.
const archiveMoveRest = 2 * time.Millisecond

// MoveArchiveIntoMonths files every flat archived chat into its month folder and logs one receipt. Only a failure to
// list the archive folder is returned; a chat's own failure is counted, sampled and left where it is.
func (s *Store) MoveArchiveIntoMonths(ctx context.Context) (report ArchiveMonthMoveReport, stopped error) {
	report.Months = map[string]int{}
	started := time.Now()
	defer func() { s.logArchiveMonths(report, started, stopped) }()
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
		report.recordFailure(err)
		return report, fmt.Errorf("list archived transcripts: %w", err)
	}
	for _, dir := range archiveMonthDirs(root) {
		monthly, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				report.recordFailure(err)
			}
			continue
		}
		for _, entry := range monthly {
			if plain := archivedPlainName(entry); plain != "" && (!strings.HasSuffix(entry.Name(), gzSuffix) || !shadowedArchiveCopy(dir, plain)) {
				report.AlreadyMonthly++
			}
		}
	}
	var flatIDs []string
	for _, entry := range entries {
		plain := archivedPlainName(entry)
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(plain, "gen-"), ".jsonl"))
		if plain == "" || decodeErr != nil || len(raw) == 0 || transcriptFileName(string(raw)) != plain {
			continue
		}
		if strings.HasSuffix(entry.Name(), gzSuffix) && shadowedArchiveCopy(root, plain) {
			continue // the leftover copy of a plain or active one: not a chat of its own
		}
		flatIDs = append(flatIDs, string(raw))
	}
	report.Listed = len(flatIDs)
	if len(flatIDs) == 0 {
		return report, nil
	}

	// This one boot scan reads by the path it listed. Let it finish before
	// moving anything so command and operation evidence cannot slip past it.
	index := workCommandIndexFor(files)
	index.start()
	select {
	case <-ctx.Done():
		return report, ctx.Err()
	case <-index.ready:
	}
	for _, id := range flatIDs {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		month, moveErr := s.fileArchivedChat(files, id)
		switch {
		case errors.Is(moveErr, os.ErrNotExist):
			report.Gone++ // restored, deleted or moved meanwhile
		case moveErr != nil:
			report.recordFailure(fmt.Errorf("conversation %s: %w", id, moveErr))
			s.log.Debug("conversation archive month move could not finish", "module", "conversation", "conversation_id", id, "cause", moveErr.Error())
		case month != "":
			report.Moved++
			report.Months[month]++
		}
		time.Sleep(archiveMoveRest)
	}
	return report, nil
}

func (r *ArchiveMonthMoveReport) recordFailure(err error) {
	r.Failed++
	if len(r.FailedSample) < 5 {
		r.FailedSample = append(r.FailedSample, err.Error())
	}
}

// fileArchivedChat moves one flat archived chat and its summary into its month folder under the chat's locks.
func (s *Store) fileArchivedChat(files *TranscriptFiles, id string) (string, error) {
	defer files.lockCommit(id, "archive_month_move")()
	defer files.lockConv(id, "archive_month_move")()
	root := files.archiveRoot()
	name := transcriptFileName(id)
	var moving []string // what is flat now: the compressed file and/or a plain archive made before compression
	var fileInfo os.FileInfo
	for _, candidate := range []string{name + gzSuffix, name} {
		info, err := os.Stat(filepath.Join(root, candidate))
		switch {
		case err == nil:
			moving, fileInfo = append(moving, candidate), info // the plain archive wins when both exist
		case !errors.Is(err, os.ErrNotExist):
			return "", fmt.Errorf("read %s before moving: %w", candidate, err)
		}
	}
	if len(moving) == 0 || (len(moving) == 1 && isGzipPath(moving[0]) && shadowedArchiveCopy(root, name)) {
		return "", os.ErrNotExist
	}
	summaryName := strings.TrimSuffix(name, ".jsonl") + ".json"
	lastActivity := s.flatArchiveActivity(root, id, name, summaryName, fileInfo)
	month := archiveMonthFor(lastActivity, fileInfo.ModTime())
	monthDir := archiveMonthPath(root, month)
	if known := archiveDirOf(root, id); known != root && known != monthDir {
		if plain, gz, err := archivedForms(filepath.Join(known, name)); err != nil || plain || gz {
			return "", fmt.Errorf("another month already holds this conversation (%s): %v", filepath.Base(known), err)
		}
	}
	if err := os.MkdirAll(monthDir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", month, err)
	}
	if plain, gz, err := archivedForms(filepath.Join(monthDir, name)); err != nil {
		return "", err
	} else if plain || gz {
		return "", fmt.Errorf("%s already holds %s; both kept, this one stays flat", month, name)
	}
	for i, file := range moving {
		if err := os.Rename(filepath.Join(root, file), filepath.Join(monthDir, file)); err != nil {
			if i > 0 {
				// Only the old gzip duplicate can have moved before the
				// authoritative plain file. Keep both if rollback fails.
				err = errors.Join(err, os.Rename(filepath.Join(monthDir, moving[0]), filepath.Join(root, moving[0])))
				files.notePlacementChange()
			}
			return "", fmt.Errorf("move %s into %s: %w", file, month, err)
		}
	}
	noteArchivedMonth(root, id, month)
	from, to := filepath.Join(root, summaryFolder, summaryName), filepath.Join(monthDir, summaryFolder, summaryName)
	if err := moveFlatArchiveSummary(from, to); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Debug("conversation archive month move: summary not moved with its chat", "module", "conversation", "conversation_id", id,
			"cause", err.Error(), "effect", "it is made again from the transcript the next time it is needed; the leftover is removed by the storage sweep")
	}
	files.notePlacementChange()
	return month, nil
}

func (s *Store) flatArchiveActivity(root, id, name, summaryName string, info os.FileInfo) time.Time {
	sum, _, err := readSummaryFile(filepath.Join(root, summaryFolder, summaryName))
	if err == nil && sum.describes(info) && sum.Facts != nil && !sum.Facts.UpdatedAt.IsZero() {
		return sum.Facts.UpdatedAt
	}
	transcriptID, err := TranscriptID(id)
	if err != nil {
		return time.Time{}
	}
	state, err := readTranscriptFile(filepath.Join(root, name), id, transcriptID, true)
	if err == nil {
		var facts conversationFacts
		facts, err = factsOfState(seam.OpaqueID(id), state)
		if err == nil {
			return facts.UpdatedAt
		}
	}
	s.log.Debug("conversation archive month move: activity unavailable, using file time", "module", "conversation", "conversation_id", id, "cause", err.Error())
	return time.Time{}
}

func moveFlatArchiveSummary(from, to string) error {
	if _, err := os.Stat(from); err != nil {
		return err
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("summary destination already exists: %s", filepath.Base(to))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// logArchiveMonths is the pass's receipt.
func (s *Store) logArchiveMonths(r ArchiveMonthMoveReport, started time.Time, stopped error) {
	months := make([]string, 0, len(r.Months))
	for month, n := range r.Months {
		months = append(months, fmt.Sprintf("%s=%d", month, n))
	}
	sort.Strings(months)
	args := []any{"module", string(seam.ModuleConversation), "listed", r.Listed, "moved", r.Moved, "already_monthly", r.AlreadyMonthly, "months", months, "gone", r.Gone,
		"failed", r.Failed, "failed_sample", r.FailedSample, "elapsed_ms", time.Since(started).Milliseconds()}
	if stopped != nil {
		args = append(args, "stopped", stopped.Error(), "effect", "the rest is filed at the next start")
	}
	s.log.Info("conversation archive filed by month", args...)
}
