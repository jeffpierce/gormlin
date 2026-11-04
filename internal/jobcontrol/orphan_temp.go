package jobcontrol

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const sandboxTempPrefix = "gormlin-sbx-"

func (a *Authority) logTempHeld(job seam.JobRecord, cause string) {
	if job.LaunchTemp != "" {
		a.repeats.Fail(a.Logger, slog.LevelWarn, "temp:"+string(job.JobAttemptID), cause, "orphan job temp folder held", "job_id", job.JobID, "job_attempt_id", job.JobAttemptID, "cause", cause, "effect", "temp folder kept on disk until the owner is resolved")
	}
}

// releaseOrphanTemp removes a dead job's sandbox temp folder. It only deletes
// a gormlin-sbx-* folder directly under the system temp root.
func (a *Authority) releaseOrphanTemp(job seam.JobRecord) {
	dir := job.LaunchTemp
	if dir == "" {
		return
	}
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err == nil {
		var parent string
		if parent, err = filepath.EvalSymlinks(filepath.Dir(dir)); err == nil && !strings.EqualFold(parent, root) {
			err = os.ErrInvalid
		}
	}
	if err != nil || !strings.HasPrefix(filepath.Base(dir), sandboxTempPrefix) {
		a.Logger.Error("orphan job temp folder refused", "job_id", job.JobID, "job_attempt_id", job.JobAttemptID,
			"cause", "not_a_sandbox_temp_folder_under_system_temp", "effect", "folder left on disk")
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		a.recordError(&execution{job: job}, "release_orphan_temp", err)
		return
	}
	a.Logger.Info("orphan job temp folder released", "job_id", job.JobID, "job_attempt_id", job.JobAttemptID)
}
