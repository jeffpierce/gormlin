package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// ArchiveStampExt names <id>.archived beside an archived envelope (jobs/archive/<kind>/<YYYY-MM>/, or the flat
// jobs/archive/<kind>/ of the old layout): the time the job was moved into the archive.
// A rename keeps a file's own times, so nothing else says how long a job has been archived; the
// delete policy counts from this file. placeDeferred writes it immediately before the envelope is
// renamed into the archive (the envelope is the last file to move), under the store lock, so an
// archived envelope never carries a time older than the move that put it there. Moving the job
// back out removes it, and the next archive writes a new one. A job archived before this file
// existed has none, and its archive time is unknown (ErrArchiveAgeUnknown): it is never deleted by age.
const ArchiveStampExt = ".archived"

type archiveStamp struct {
	ArchivedAt time.Time `json:"archived_at"`
}

// Why DeleteArchived-style commits refuse. Each is a plain fact about the job's placement now.
var (
	ErrNotArchived         = errors.New("the job is not in the archive")
	ErrArchiveAgeUnknown   = errors.New("the job's archive time is not recorded")
	ErrArchivedTooRecently = errors.New("the job was archived more recently than the delete age")
)

// UseClock replaces the clock the archive stamp reads (time.Now by default). Composition never calls it.
func (s *Store) UseClock(now func() time.Time) {
	s.mu.Lock()
	s.clock = now
	s.mu.Unlock()
}

func (s *Store) nowLocked() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

// archiveStampRel is id's stamp in home, the archive folder its envelope is in (or is going into).
func archiveStampRel(home, id string) string {
	return home + "/" + id + ArchiveStampExt
}

// writeArchiveStampLocked records that id is being archived into home now. The caller holds mu.
func (s *Store) writeArchiveStampLocked(home, id string, at time.Time) error {
	return s.files.WriteJSON(archiveStampRel(home, id), archiveStamp{ArchivedAt: at})
}

// removeArchiveStampLocked removes id's stamp in home; a stamp that is already gone is fine. The caller holds mu.
func (s *Store) removeArchiveStampLocked(home, id string) error {
	return s.files.Remove(archiveStampRel(home, id))
}

// archivedAtLocked reads when id, archived in home, was archived. ErrArchiveAgeUnknown says no readable stamp exists.
func (s *Store) archivedAtLocked(home, id string) (time.Time, error) {
	var stamp archiveStamp
	// Read through a handle that shares delete, as every envelope read does: it also runs without the jobs-home
	// mutex (ReadArchived, ArchivedAt), and a move or delete of the stamp must not fail against it (read_offlock.go).
	switch err := s.readJSONShared(archiveStampRel(home, id), &stamp); {
	case errors.Is(err, os.ErrNotExist):
		return time.Time{}, ErrArchiveAgeUnknown
	case err != nil:
		return time.Time{}, fmt.Errorf("%w: %v", ErrArchiveAgeUnknown, err)
	case stamp.ArchivedAt.IsZero():
		return time.Time{}, ErrArchiveAgeUnknown
	}
	return stamp.ArchivedAt, nil
}

// ArchivedAt says when the archived job id was moved into the archive. It is an observation for a
// report; a deletion decides under the lock itself (DeleteVerification.CommitArchived).
func (s *Store) ArchivedAt(ctx context.Context, id string) (time.Time, error) {
	finish, err := s.beginUse()
	if err != nil {
		return time.Time{}, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return time.Time{}, err
	}
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	// No jobs-home mutex: an observation for a report (read_offlock.go).
	_, folder, err := s.readPlacedEnvelope(id, func() (string, error) { return s.jobFolderLocked(id, s.kindHint(id)) })
	if err != nil {
		return time.Time{}, err
	} else if !homeArchived(folder) {
		return time.Time{}, ErrNotArchived
	}
	return s.archivedAtLocked(folder, id)
}

var ErrArchiveMonthChanged = errors.New("the job is no longer archived in this month")

// archiveGate is what a deletion that may only remove an archived job requires, checked under mu.
type archiveGate struct {
	before time.Time
	month  string
}

// check refuses unless the envelope in folder is archived and was archived before the gate's time.
func (g *archiveGate) check(s *Store, job Job, folder string) error {
	id := job.ID
	if g == nil {
		return nil
	}
	if !homeArchived(folder) {
		return fmt.Errorf("job %s: %w", id, ErrNotArchived)
	}
	if g.month != "" {
		if s.archivePlacementLocked(job, folder).Month != g.month {
			return fmt.Errorf("job %s: %w", id, ErrArchiveMonthChanged)
		}
		return nil
	}
	at, err := s.archivedAtLocked(folder, id)
	if err != nil {
		return fmt.Errorf("job %s: %w", id, err)
	}
	if !at.Before(g.before) {
		return fmt.Errorf("job %s: %w (archived %s)", id, ErrArchivedTooRecently, at.Format(time.RFC3339))
	}
	return nil
}

// ArchiveStampRow is one archived job, when it was archived and the folder it is in (data-root relative).
type ArchiveStampRow struct {
	ID     string
	At     time.Time
	Folder string
}

// ArchiveStamps lists every archive stamp of every kind whose archived envelope is beside it, and says how many
// archived envelopes have none (archived before the stamp existed: their age is unknown). It reads names and the
// small stamp files only, never an envelope, and holds no lock while listing: a stamp is written whole by rename.
// It is how the storage sweep picks what may be due; the deletion itself decides again, under the lock, from the
// stamp as it is then. A stamp (.archived or .restored) whose job has no envelope any more (a person deleted it by
// hand) is never a row: it is removed (stray_stamp.go), with one INFO line for the whole listing.
func (s *Store) ArchiveStamps(ctx context.Context) (rows []ArchiveStampRow, unstamped int, err error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, 0, err
	}
	defer finish()
	kinds, err := s.knownKinds(true)
	if err != nil {
		return nil, 0, err
	}
	var strays strayStamps
	defer s.logStrays(&strays)
	for _, kind := range kinds {
		kindRows, kindUnstamped, err := s.archiveStampsOf(ctx, kind, &strays)
		if err != nil {
			return nil, 0, err
		}
		if err := s.dropStrayRestoreStamps(ctx, kind, &strays); err != nil {
			return nil, 0, err
		}
		rows, unstamped = append(rows, kindRows...), unstamped+kindUnstamped
	}
	return rows, unstamped, nil
}

func (s *Store) archiveStampsOf(ctx context.Context, kind string, strays *strayStamps) (rows []ArchiveStampRow, unstamped int, err error) {
	for _, folder := range s.archiveHomes(kind) {
		folderRows, folderUnstamped, err := s.archiveStampsIn(ctx, kind, folder, strays)
		if err != nil {
			return nil, 0, err
		}
		rows, unstamped = append(rows, folderRows...), unstamped+folderUnstamped
	}
	return rows, unstamped, nil
}

// archiveStampsIn is archiveStampsOf for one archive folder of kind. A folder that is gone lists nothing.
func (s *Store) archiveStampsIn(ctx context.Context, kind, folder string, strays *strayStamps) (rows []ArchiveStampRow, unstamped int, err error) {
	stamps, err := s.files.List(folder, ArchiveStampExt)
	if err != nil {
		return nil, 0, err
	}
	envelopes, err := s.files.List(folder, ".json")
	if err != nil {
		return nil, 0, err
	}
	archived := make(map[string]bool, len(envelopes))
	for _, name := range envelopes {
		archived[strings.TrimSuffix(name, ".json")] = true
	}
	stamped := make(map[string]bool, len(stamps))
	for _, name := range stamps {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		id := strings.TrimSuffix(name, ArchiveStampExt)
		if !archived[id] {
			s.dropStrayStamp(kind, id, folder+"/"+name, strays) // its job was deleted, or restored and the stamp stayed
			continue
		}
		var stamp archiveStamp
		if s.files.ReadJSON(folder+"/"+name, &stamp) != nil || stamp.ArchivedAt.IsZero() {
			continue // unreadable or empty: its age is unknown, so it is never due
		}
		stamped[id] = true
		rows = append(rows, ArchiveStampRow{ID: id, At: stamp.ArchivedAt, Folder: folder})
	}
	for id := range archived {
		if !stamped[id] {
			unstamped++
		}
	}
	return rows, unstamped, nil
}
