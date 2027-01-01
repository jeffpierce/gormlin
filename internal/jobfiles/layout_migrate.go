package jobfiles

import (
	"time"
)

// Before the kind folders (layout.go) every job lived flat in jobs/ and jobs/archive/. The first Open of a data root
// in a process moves whatever is still flat into its kind's folder, before any reader of that root runs, and logs a
// receipt: files moved per kind, bytes, elapsed per phase, every failure with its cause. Run again it finds nothing
// (or only what it could not move, named again): it is the same pass at every start, idempotent.
//
// Renaming tens of thousands of files one by one is slow on Windows (about 2 ms each here, and many times slower
// when several are renamed at once in one folder), so a flat folder is moved whole: jobs/ becomes jobs/<kind> and
// jobs/archive/ becomes jobs/archive/<kind> for the kind most of its jobs have (layout_migrate_bulk.go), and only
// the files of the other kinds are then moved one by one. Live data: two folder renames and about 2,000 single
// moves instead of 51,000. A folder with few jobs, or one that already has kind folders, is moved file by file.
//
// Crash safety. Each step is a rename on one volume: a file or folder is in its old place or its new one, never
// both and never neither. Before the first folder rename a marker (jobs-index/layout-migration.json) records the
// plan; each finished step is recorded in it, so a start interrupted between steps finishes the same plan, and it
// is removed only after every misplaced file was moved. A single move never overwrites: a file whose target exists
// is kept where it is and named in a warning. A file whose job cannot be told (an envelope that cannot be read, a
// sidecar with no envelope anywhere) stays where it is; in the old flat folders it is named at every start.

// bulkMinimum is the fewest envelopes of one kind in a flat folder for the folder to be moved whole.
const bulkMinimum = 200

// migrateFlatLayout runs the pass for s's root. Only a failure to list or record the plan is returned: without
// them nothing about the jobs home can be trusted.
func migrateFlatLayout(s *Store) error {
	started := time.Now()
	receipt := newMigrateReceipt()
	plan, err := s.readLayoutPlan()
	if err != nil {
		return s.migrationFailed("the migration plan of an interrupted start could not be read", err)
	}
	resumed := plan != nil
	if resumed { // finish the folder renames an interrupted start began, before anything is listed
		receipt.resumed = true
		bulkStarted := time.Now()
		s.runBulk(plan, nil, nil, receipt)
		receipt.bulkMS = time.Since(bulkStarted).Milliseconds()
	}
	flat, err := listFlat(s)
	if err != nil {
		return s.migrationFailed("the old flat folders could not be listed", err)
	}
	if plan == nil && len(flat) == 0 {
		s.log.Debug("jobs layout: nothing left in the old flat folders", "module", "jobs", "elapsed_ms", time.Since(started).Milliseconds())
		return nil
	}
	flatCount := len(flat)
	readStarted := time.Now()
	kindOf := s.readFlatKinds(flat)
	if resumed {
		for _, folder := range plan.Sort { // a crashed pass may have left any of these folders unsorted
			s.readFolderKinds(folder, kindOf)
		}
	}
	receipt.readMS = time.Since(readStarted).Milliseconds()
	if plan == nil {
		plan = s.planBulk(flat, kindOf)
		if plan != nil {
			if err := s.writeLayoutPlan(plan); err != nil {
				return s.migrationFailed("the migration plan could not be recorded", err)
			}
		}
	}
	if plan != nil && !resumed {
		bulkStarted := time.Now()
		s.runBulk(plan, flat, kindOf, receipt)
		receipt.bulkMS = time.Since(bulkStarted).Milliseconds()
		if flat, err = listFlat(s); err != nil { // what the folder renames left flat
			return s.migrationFailed("the old flat folders could not be listed after the folder renames", err)
		}
	}
	movesStarted := time.Now()
	for _, f := range flat {
		s.placeFlatFile(f, kindOf, receipt, true)
	}
	if plan != nil {
		for _, folder := range plan.Sort {
			s.sortFolder(folder, kindOf, receipt)
		}
		if err := s.removeLayoutPlan(); err != nil {
			s.log.Warn("jobs layout migration plan was not removed", "module", "jobs", "cause", err.Error(),
				"effect", "the next start sorts the moved folders again (reads their envelopes) and then removes it")
		}
	}
	receipt.movesMS = time.Since(movesStarted).Milliseconds()
	receipt.log(s.log, flatCount, time.Since(started))
	return nil
}

func (s *Store) migrationFailed(what string, err error) error {
	s.log.Error("jobs layout migration stopped", "module", "jobs", "cause", what+": "+err.Error(), "effect", "the jobs home is not opened")
	return err
}

// placeFlatFile moves one file into the folder of its job's kind (kindOf, or a stat per kind folder for a job an
// earlier pass already moved). flatHome says whether f is in an old flat folder (left there with a warning when
// its job cannot be told) or in a kind folder (an orphan there is left quietly: the orphan listing shows it).
func (s *Store) placeFlatFile(f flatFile, kindOf map[string]string, receipt *migrateReceipt, flatHome bool) {
	kind, known := kindOf[f.id]
	if !known && f.ext != "" {
		if home, err := s.uniqueLocked(f.id, ".json", ""); err == nil && home != "" {
			kind, known = homeKind(home), true
		}
	}
	switch {
	case !known || kind == "":
		if flatHome {
			cause := "no envelope for this job id in any kind folder or the old layout; kept where it is"
			if f.ext == "" {
				cause = "its kind could not be read; kept where it is"
			}
			receipt.fail(f, cause, true)
		}
		return
	case !flatHome && kind == homeKind(f.folder):
		return // already in its kind's folder
	}
	if err := s.migrateMove(f, kind); err != nil {
		receipt.fail(f, err.Error(), false)
		return
	}
	receipt.moved(kind, f)
}

// sortFolder moves every file of a folder moved whole whose job is of another kind into that kind's folder.
func (s *Store) sortFolder(folder string, kindOf map[string]string, receipt *migrateReceipt) {
	files, err := listFolderFiles(s, folder, homeArchived(folder))
	if err != nil {
		receipt.fail(flatFile{folder: folder, name: "*"}, "folder could not be listed for sorting: "+err.Error(), false)
		return
	}
	for _, f := range files {
		s.placeFlatFile(f, kindOf, receipt, false)
	}
}

// migrateMove renames one file into kind's folder, never over an existing file.
func (s *Store) migrateMove(f flatFile, kind string) error {
	to := homeFor(kind, f.archived) + "/" + f.name
	if ok, err := s.exists(to); err != nil {
		return err
	} else if ok {
		return errTargetExists(to)
	}
	var err error
	for attempt := 0; attempt < 4; attempt++ { // a reader outside Gormlin (an indexer, a scanner) can hold it briefly
		if err = s.files.Move(flatRel(f), to); err == nil || IsMissing(err) {
			break
		}
		time.Sleep(time.Duration(5<<attempt) * time.Millisecond)
	}
	if IsMissing(err) {
		return nil // moved by an earlier pass between the listing and now
	}
	return err
}
