package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Jobs archived before month folders existed lie flat in jobs/archive/<kind>/. MoveArchiveIntoMonths files each one
// into jobs/archive/<kind>/<YYYY-MM>/ (JobArchiveMonth: its last activity, else when it was created, else its archive
// stamp). It runs once per start, in the background after the chat has painted (cmd/gormlin archive_months.go).
//
// The approach is the kind-folder migration's (layout_migrate.go), one job at a time: every step is a rename on one
// volume, a file is in its old place or its new one, never both and never neither, and a rename never replaces a
// file that is already there. The sidecars and the stamp go first and the envelope last, so a start that stops
// half way leaves the envelope flat and the next start finishes it; readers look in both places (idHomes) meanwhile.
// Each job is moved under its placement lease and the jobs-home lock, held only for that job's renames, and the mover
// rests between jobs, so a person's archive, restore or delete waits for one job at most. A job whose placement is
// busy (its owner is writing it) is left for the next start.

// ArchiveMonthReport is what one MoveArchiveIntoMonths did.
type ArchiveMonthReport struct {
	Listed, Moved, Busy, Gone, Failed int
	Months                            map[string]int // month -> jobs moved into it
	Skipped                           []string       // kinds left flat
	FailedSample                      []string       // the first few failures, "id: cause"
}

// archiveMoveRest is how long the mover rests after each job, so the jobs-home lock is free between jobs.
const archiveMoveRest = 2 * time.Millisecond

// MoveArchiveIntoMonths files every flat archived job of every kind except skip into its month folder and logs one
// INFO receipt. Only a failure to list a kind's flat folder is returned; each job's own failure is counted, sampled
// and left where it is (still read there).
func (s *Store) MoveArchiveIntoMonths(ctx context.Context, skip ...string) (ArchiveMonthReport, error) {
	report := ArchiveMonthReport{Months: map[string]int{}}
	finish, err := s.beginUse()
	if err != nil {
		return report, err
	}
	defer finish()
	started := time.Now()
	kinds, err := s.knownKinds(true)
	if err != nil {
		return report, err
	}
	skipped := map[string]bool{}
	for _, kind := range skip {
		skipped[kind] = true
	}
	for _, kind := range kinds {
		names, err := s.files.List(KindArchiveFolder(kind), ".json")
		if err != nil {
			return report, err
		}
		if len(names) == 0 {
			continue
		}
		if skipped[kind] {
			report.Skipped = append(report.Skipped, fmt.Sprintf("%s (%d)", kind, len(names)))
			continue
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				s.logArchiveMonths(report, started, err)
				return report, err
			}
			report.Listed++
			s.moveIntoMonth(kind, strings.TrimSuffix(name, ".json"), &report)
			time.Sleep(archiveMoveRest)
		}
	}
	s.logArchiveMonths(report, started, nil)
	return report, nil
}

// moveIntoMonth files one flat archived job, counting what happened in report.
func (s *Store) moveIntoMonth(kind, id string, report *ArchiveMonthReport) {
	if !validID.MatchString(id) {
		return
	}
	lease, err := s.tryBeginPlacement(id)
	if errors.Is(err, ErrFinalizationBusy) {
		report.Busy++
		s.log.Debug("jobs archive month move: job busy, left for the next start", "module", "jobs", "job_id", id, "kind", kind)
		return
	}
	if err != nil {
		s.archiveMoveFailed(report, id, err)
		return
	}
	defer lease.Release()
	month, err := func() (string, error) {
		defer s.lockFor("archive month move")()
		return s.moveIntoMonthLocked(kind, id)
	}()
	switch {
	case IsMissing(err):
		report.Gone++ // restored, deleted or moved meanwhile, by a person or by hand
	case err != nil:
		s.archiveMoveFailed(report, id, err)
	case month != "":
		report.Moved++
		report.Months[month]++
		s.log.Debug("jobs archive month move: job filed", "module", "jobs", "job_id", id, "kind", kind, "month", month)
	}
}

// moveIntoMonthLocked moves id's files from the flat archive folder into its month folder. The caller holds mu and
// id's placement lease. It returns the month, or "" when the job is no longer flat.
func (s *Store) moveIntoMonthLocked(kind, id string) (string, error) {
	flat := KindArchiveFolder(kind)
	job, folder, err := s.readRetainedLocked(id, kind)
	if err != nil {
		return "", err
	}
	if folder != flat {
		return "", nil
	}
	fallback, stampErr := s.archivedAtLocked(flat, id)
	if stampErr != nil {
		fallback = s.nowLocked()
	}
	month := JobArchiveMonth(job, fallback)
	to := KindArchiveMonthFolder(kind, month)
	s.noteArchivedIn(kind, id, month)
	s.noteSidecarsLocked(id)
	s.dropScannedLocked(scanKey(flat, id))
	for _, ext := range append(append([]string(nil), Sidecars...), ArchiveStampExt, ".json") { // the envelope last
		if err := s.moveNoReplace(flat+"/"+id+ext, to+"/"+id+ext); err != nil {
			return "", fmt.Errorf("move %s%s into %s (what moved stays there and is read there; the rest is moved next start): %w", id, ext, to, err)
		}
	}
	return month, nil
}

// moveNoReplace renames from to to unless to exists; a missing from is nothing to move.
func (s *Store) moveNoReplace(from, to string) error {
	if ok, err := s.exists(from); err != nil || !ok {
		return err
	}
	if ok, err := s.exists(to); err != nil {
		return err
	} else if ok {
		return errTargetExists(to)
	}
	return s.files.Move(from, to)
}

func (s *Store) archiveMoveFailed(report *ArchiveMonthReport, id string, err error) {
	report.Failed++
	if len(report.FailedSample) < 5 {
		report.FailedSample = append(report.FailedSample, id+": "+err.Error())
	}
	s.log.Debug("jobs archive month move: job left flat", "module", "jobs", "job_id", id, "cause", err.Error())
}

// logArchiveMonths is the pass's receipt: one INFO line when it listed anything, else DEBUG.
func (s *Store) logArchiveMonths(r ArchiveMonthReport, started time.Time, stopped error) {
	months := make([]string, 0, len(r.Months))
	for month, n := range r.Months {
		months = append(months, fmt.Sprintf("%s=%d", month, n))
	}
	sort.Strings(months)
	args := []any{"module", "jobs", "listed", r.Listed, "moved", r.Moved, "months", months, "busy", r.Busy, "gone", r.Gone,
		"failed", r.Failed, "failed_sample", r.FailedSample, "skipped_kinds", r.Skipped, "elapsed_ms", time.Since(started).Milliseconds()}
	if stopped != nil {
		args = append(args, "stopped", stopped.Error(), "effect", "the rest is filed at the next start")
	}
	if r.Listed == 0 && stopped == nil {
		s.log.Debug("jobs archive filed by month: nothing was flat", args...)
		return
	}
	s.log.Info("jobs archive filed by month", args...)
}
