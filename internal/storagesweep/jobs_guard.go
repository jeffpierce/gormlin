package storagesweep

import (
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func jobTime(job jobfiles.Job) time.Time {
	if job.UpdatedAt.IsZero() {
		return job.CreatedAt
	}
	return job.UpdatedAt
}

// refusal carries the rule decision through the lifecycle's wrapped error.
type refusal struct {
	code  string
	cause error
}

func (r refusal) Error() string {
	if r.cause != nil {
		return r.code + ": " + r.cause.Error()
	}
	return r.code
}
func (r refusal) Unwrap() error { return r.cause }

// archivedItemBytes is the disk space of an archived job: in folder when the listing named it, else in its kind's
// flat archive folder or the month folder that holds it (jobs/archive/<kind>/<YYYY-MM>/, jobfiles archive_months.go).
func (p *pass) archivedItemBytes(kind, id, folder string) int64 {
	if folder != "" {
		return p.itemBytes(folder, id)
	}
	if size := p.itemBytes(jobfiles.KindArchiveFolder(kind), id); size > 0 {
		return size
	}
	archive := filepath.Join(p.s.cfg.Files.Root(), filepath.FromSlash(jobfiles.KindArchiveFolder(kind)))
	matches, _ := filepath.Glob(filepath.Join(archive, "*", id+".json")) // a job id holds no pattern characters
	for _, match := range matches {
		if month := filepath.Base(filepath.Dir(match)); jobfiles.IsArchiveMonth(month) {
			return p.itemBytes(jobfiles.KindArchiveMonthFolder(kind, month), id)
		}
	}
	return 0
}

// itemBytes is the disk space of one job in folder (its kind's active or archive folder): its envelope and every
// declared sidecar (a file or a folder).
func (p *pass) itemBytes(folder, id string) int64 {
	var total int64
	base := filepath.Join(p.s.cfg.Files.Root(), filepath.FromSlash(folder), id)
	for _, ext := range append([]string{".json"}, jobfiles.Sidecars...) {
		total += sizeOf(base + ext)
	}
	return total
}

func sizeOf(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
