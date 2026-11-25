package jobfiles

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// Archived jobs are kept by month (ruling gormlin:198): jobs/archive/<kind>/<YYYY-MM>/<id>.json, with the job's
// sidecars and its .archived stamp beside it. The month is the local calendar month of the job's last activity
// (UpdatedAt, or the time of archiving when unknown), so a person can delete a whole
// month of old work by hand, and the Archived view groups by the same month. The month folder sits under the kind
// folder, never directly under jobs/archive/, where every folder name is read as a kind (checkKind).
//
// Jobs archived before months existed lie flat in jobs/archive/<kind>/ until the boot mover puts them in their month
// (archive_month_move.go); every reader looks in the flat folder too (archiveHomes), so nothing is lost meanwhile.
//
// This file is the one place that names an archive folder. archiveHomes is every archive folder of a kind (for a
// listing); archivedHome is the one that holds a given job (for a lookup). Which month holds which id is kept in
// memory (archiveMonths), read from the month folders' names the first time a kind is looked up and kept up to date
// by every archive, restore, delete and move this process makes, so a lookup by id stats at most three paths, as it
// did with one archive folder (the active folder, the flat archive folder and the job's month folder).
//
// A person may delete files or a whole month folder by hand at any time. A lookup then stats a missing path and
// finds no job there; a listing skips a missing folder and logs it at INFO.

var monthFolderName = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)

// IsArchiveMonth reports whether name is a month folder name, YYYY-MM.
func IsArchiveMonth(name string) bool { return monthFolderName.MatchString(name) }

// MonthOf is the month folder name of t in local time: what a person sees in their calendar.
func MonthOf(t time.Time) string { return t.Local().Format("2006-01") }

// JobArchiveMonth is the month of the last activity, or the archive time if unknown.
func JobArchiveMonth(job Job, fallback time.Time) string {
	if !job.UpdatedAt.IsZero() {
		return MonthOf(job.UpdatedAt)
	}
	return MonthOf(fallback)
}

// KindArchiveMonthFolder is the folder that holds kind's jobs archived under month: jobs/archive/<kind>/<YYYY-MM>.
func KindArchiveMonthFolder(kind, month string) string { return KindArchiveFolder(kind) + "/" + month }

// archiveMonths is, per kind, the month folders that exist and which month folder holds each id's files.
type archiveMonths struct {
	mu    sync.Mutex
	kinds map[string]*kindMonths
}

type kindMonths struct {
	months map[string]bool
	where  map[string]string // id -> month
}

// monthsOf returns kind's months, reading its month folders the first time. The caller holds m.mu.
func (s *Store) monthsOfLocked(kind string) *kindMonths {
	m := &s.months
	if km := m.kinds[kind]; km != nil {
		return km
	}
	if m.kinds == nil {
		m.kinds = map[string]*kindMonths{}
	}
	km := &kindMonths{months: map[string]bool{}, where: map[string]string{}}
	m.kinds[kind] = km
	started := time.Now()
	names, err := s.readMonthNames(kind)
	if err != nil {
		return km
	}
	for _, month := range names {
		s.readMonthIDs(kind, month, km)
	}
	if len(km.months) > 0 {
		s.log.Debug("jobs archive months read", "module", "jobs", "kind", kind, "months", len(km.months), "ids", len(km.where),
			"elapsed_us", time.Since(started).Microseconds())
	}
	return km
}

// readMonthNames lists the month folders in kind's archive folder ("" when there is none).
func (s *Store) readMonthNames(kind string) ([]string, error) {
	names, err := archiveMonthNames(s.files, kind)
	if err != nil {
		s.log.Debug("jobs archive months not listed", "module", "jobs", "kind", kind, "cause", err.Error(),
			"effect", "only the flat archive folder is read until the next listing")
	}
	return names, err
}

// KindArchiveFolders lists the flat and monthly archive folders for file-only readers.
func KindArchiveFolders(files *filestore.Store, kind string) ([]string, error) {
	months, err := archiveMonthNames(files, kind)
	if err != nil {
		return nil, err
	}
	folders := []string{KindArchiveFolder(kind)}
	for _, month := range months {
		folders = append(folders, KindArchiveMonthFolder(kind, month))
	}
	return folders, nil
}

func archiveMonthNames(files *filestore.Store, kind string) ([]string, error) {
	abs, err := files.Path(KindArchiveFolder(kind))
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if IsMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && IsArchiveMonth(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// readMonthIDs records month and the id of every file in its folder (envelopes, sidecars, stamps).
func (s *Store) readMonthIDs(kind, month string, km *kindMonths) {
	km.months[month] = true
	abs, err := s.files.Path(KindArchiveMonthFolder(kind, month))
	if err != nil {
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if id := perIDName(entry.Name()); id != "" {
			km.where[id] = month
		}
	}
}

// perIDName is the job id a file of a job folder belongs to: its name without the envelope, sidecar or stamp
// extension ("" for a temp file or a name that is none of them). An id may itself hold dots.
func perIDName(name string) string {
	if strings.HasPrefix(name, ".") {
		return ""
	}
	for _, ext := range archivedFileExts {
		if id, ok := strings.CutSuffix(name, ext); ok && validID.MatchString(id) {
			return id
		}
	}
	return ""
}

// archivedFileExts is every file a job keeps: its envelope, its sidecars and its stamps.
var archivedFileExts = append([]string{".json"}, leftoverExts...)

// archiveHomes is every archive folder of kind, the flat one first then each month folder, for a listing. The month
// folders are read again from disk (a listing already reads every folder it returns), so a month a person deleted by
// hand is forgotten here and one this process does not know yet is read.
func (s *Store) archiveHomes(kind string) []string {
	m := &s.months
	m.mu.Lock()
	km := s.monthsOfLocked(kind)
	names, err := s.readMonthNames(kind)
	if err != nil {
		// An inaccessible parent is not evidence that its month folders vanished.
		for month := range km.months {
			names = append(names, month)
		}
	}
	present := make(map[string]bool, len(names))
	for _, month := range names {
		present[month] = true
		if !km.months[month] {
			s.readMonthIDs(kind, month, km)
		}
	}
	var gone []string
	for month := range km.months {
		if !present[month] {
			gone = append(gone, month)
			delete(km.months, month)
		}
	}
	if len(gone) > 0 {
		for id, month := range km.where {
			if !km.months[month] {
				delete(km.where, id)
			}
		}
	}
	m.mu.Unlock()
	if len(gone) > 0 {
		s.log.Info("jobs archive month folders gone, forgotten", "module", "jobs", "kind", kind, "months", gone,
			"cause", "the folders are no longer on disk")
	}
	sort.Strings(names)
	homes := make([]string, 0, len(names)+1)
	homes = append(homes, KindArchiveFolder(kind))
	for _, month := range names {
		homes = append(homes, KindArchiveMonthFolder(kind, month))
	}
	return homes
}

// kindHomes is the active folder of kind and every archive folder of it.
func (s *Store) kindHomes(kind string) []string {
	return append([]string{KindFolder(kind)}, s.archiveHomes(kind)...)
}

// archivedHome is the archive folder that holds (or would hold) id's files: its month folder when one is known,
// else the flat archive folder. It reads no folder after the kind's first lookup.
func (s *Store) archivedHome(kind, id string) string {
	m := &s.months
	m.mu.Lock()
	month := s.monthsOfLocked(kind).where[id]
	m.mu.Unlock()
	if month == "" {
		return KindArchiveFolder(kind)
	}
	return KindArchiveMonthFolder(kind, month)
}

// idHomes is every folder that can hold id's files: the active folder, the flat archive folder and its month folder.
func (s *Store) idHomes(kind, id string) []string {
	homes := []string{KindFolder(kind), KindArchiveFolder(kind)}
	if month := s.archivedHome(kind, id); month != KindArchiveFolder(kind) {
		homes = append(homes, month)
	}
	return homes
}

// idArchiveHomes is idHomes without the active folder.
func (s *Store) idArchiveHomes(kind, id string) []string { return s.idHomes(kind, id)[1:] }

// prepareArchiveMonth creates the folder and indexes the destination together. Listings cannot
// discard the destination from the index between preparation and the first rename.
func (s *Store) prepareArchiveMonth(kind, id, month string) error {
	m := &s.months
	m.mu.Lock()
	defer m.mu.Unlock()
	km := s.monthsOfLocked(kind)
	dir, err := s.files.Path(KindArchiveMonthFolder(kind, month))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	km.months[month] = true
	km.where[id] = month
	return nil
}

// forgetArchived drops id's month once its files left the archive (restored or deleted).
func (s *Store) forgetArchived(kind, id string) {
	m := &s.months
	m.mu.Lock()
	if km := m.kinds[kind]; km != nil {
		delete(km.where, id)
	}
	m.mu.Unlock()
}
