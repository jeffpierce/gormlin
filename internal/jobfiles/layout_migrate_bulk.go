package jobfiles

import (
	"fmt"
	"os"
	"time"
)

// layoutPlanFile records a migration that moves whole folders, from before its first folder rename until every
// file of another kind was moved out of them. It is beside the active set, never under jobs/ (a folder rename
// would carry it along).
const layoutPlanFile = "jobs-index/layout-migration.json"

// layoutPlan is that record. A kind is "" when its flat folder is moved file by file.
type layoutPlan struct {
	ActiveKind  string   `json:"active_kind,omitempty"`  // jobs/ becomes jobs/<ActiveKind>
	ArchiveKind string   `json:"archive_kind,omitempty"` // jobs/archive/ becomes jobs/archive/<ArchiveKind>
	ArchiveDone bool     `json:"archive_done"`
	ActiveDone  bool     `json:"active_done"`
	Sort        []string `json:"sort"` // the folders moved whole, whose files of other kinds are still to be moved
}

func (s *Store) readLayoutPlan() (*layoutPlan, error) {
	var plan layoutPlan
	err := s.files.ReadJSON(layoutPlanFile, &plan)
	if IsMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &plan, nil
}

func (s *Store) writeLayoutPlan(plan *layoutPlan) error {
	return s.files.WriteJSON(layoutPlanFile, plan)
}

func (s *Store) removeLayoutPlan() error { return s.files.Remove(layoutPlanFile) }

// planBulk picks, for each flat folder, the kind most of its envelopes have, when there are at least bulkMinimum
// of them and the folder has no kind folders yet. nil when both folders are moved file by file.
func (s *Store) planBulk(flat []flatFile, kindOf map[string]string) *layoutPlan {
	counts := [2]map[string]int{{}, {}}
	for _, f := range flat {
		if kind := kindOf[f.id]; f.ext == "" && kind != "" {
			side := 0
			if f.archived {
				side = 1
			}
			counts[side][kind]++
		}
	}
	pick := func(side int, folder string) string {
		best, most := "", 0
		for kind, n := range counts[side] {
			if n > most || (n == most && kind < best) {
				best, most = kind, n
			}
		}
		if most < bulkMinimum || s.hasKindFolders(folder) {
			return ""
		}
		return best
	}
	plan := &layoutPlan{ActiveKind: pick(0, Folder), ArchiveKind: pick(1, ArchiveFolder)}
	if plan.ActiveKind == "" && plan.ArchiveKind == "" {
		return nil
	}
	if plan.ArchiveKind != "" {
		plan.Sort = append(plan.Sort, KindArchiveFolder(plan.ArchiveKind))
	}
	if plan.ActiveKind != "" {
		plan.Sort = append(plan.Sort, KindFolder(plan.ActiveKind))
	}
	return plan
}

func (s *Store) hasKindFolders(folder string) bool {
	abs, err := s.files.Path(folder)
	if err != nil {
		return true
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return !IsMissing(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && checkKind(entry.Name()) == nil {
			return true
		}
	}
	return false
}

// runBulk carries out (or finishes) the folder renames of plan. The archive goes first, then jobs/ itself (which
// carries the archive inside it for one step). A rename that keeps failing gives that folder back to the file by
// file moves; the plan records each finished step.
func (s *Store) runBulk(plan *layoutPlan, flat []flatFile, kindOf map[string]string, receipt *migrateReceipt) {
	if plan.ArchiveKind != "" && !plan.ArchiveDone {
		err := s.bulkRename(ArchiveFolder, Folder+"/.archive-bulk", KindArchiveFolder(plan.ArchiveKind), "")
		s.finishBulkStep(plan, true, err, flat, kindOf, receipt)
	}
	if plan.ActiveKind != "" && !plan.ActiveDone {
		// jobs/archive travels inside jobs/ and is put back beside the kind folders right after.
		err := s.bulkRename(Folder, ".jobs-bulk", KindFolder(plan.ActiveKind), KindFolder(plan.ActiveKind)+"/archive")
		s.finishBulkStep(plan, false, err, flat, kindOf, receipt)
	}
}

// bulkRename moves folder to dest through tmp: folder -> tmp, a new empty folder, tmp -> dest (inside it). Each
// step is skipped when an interrupted start already did it. carried, when set, is a folder that travelled inside
// and is moved back to folder's archive.
func (s *Store) bulkRename(folder, tmp, dest, carried string) error {
	abs := func(rel string) string { p, _ := s.files.Path(rel); return p }
	if !pathExists(abs(tmp)) && !pathExists(abs(dest)) {
		if err := renameRetry(abs(folder), abs(tmp)); err != nil {
			return fmt.Errorf("rename %s to %s: %w", folder, tmp, err)
		}
	}
	if pathExists(abs(tmp)) {
		if err := os.MkdirAll(abs(folder), 0o700); err != nil {
			return fmt.Errorf("recreate %s: %w", folder, err)
		}
		if err := renameRetry(abs(tmp), abs(dest)); err != nil {
			return fmt.Errorf("rename %s to %s: %w", tmp, dest, err)
		}
	}
	if carried != "" && pathExists(abs(carried)) && !pathExists(abs(ArchiveFolder)) {
		if err := renameRetry(abs(carried), abs(ArchiveFolder)); err != nil {
			return fmt.Errorf("put %s back: %w", ArchiveFolder, err)
		}
	}
	return nil
}

func (s *Store) finishBulkStep(plan *layoutPlan, archive bool, err error, flat []flatFile, kindOf map[string]string, receipt *migrateReceipt) {
	kind, from, to := plan.ActiveKind, Folder, KindFolder(plan.ActiveKind)
	if archive {
		kind, from, to = plan.ArchiveKind, ArchiveFolder, KindArchiveFolder(plan.ArchiveKind)
	}
	if err != nil {
		s.log.Warn("jobs layout migration could not move a folder whole", "module", "jobs", "folder", from, "to", to, "cause", err.Error(),
			"effect", "its files are moved one by one instead (slower)")
		if archive {
			plan.ArchiveKind = ""
		} else {
			plan.ActiveKind = ""
		}
		sorted := plan.Sort[:0]
		for _, folder := range plan.Sort {
			if folder != to {
				sorted = append(sorted, folder)
			}
		}
		plan.Sort = sorted
	} else {
		if archive {
			plan.ArchiveDone = true
		} else {
			plan.ActiveDone = true
		}
		files := 0
		for _, f := range flat {
			if f.archived == archive && kindOf[f.id] == kind {
				receipt.moved(kind, f)
				files++
			}
		}
		receipt.bulk = append(receipt.bulk, fmt.Sprintf("%s -> %s (%d files of kind %s)", from, to, files, kind))
	}
	if werr := s.writeLayoutPlan(plan); werr != nil {
		s.log.Warn("jobs layout migration plan was not updated", "module", "jobs", "cause", werr.Error(),
			"effect", "an interrupted start redoes the step from the folders it finds")
	}
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// renameRetry renames, retrying briefly: a folder rename fails while another program has a file inside it open.
func renameRetry(from, to string) error {
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(time.Duration(20<<attempt) * time.Millisecond)
	}
	return err
}
