package seam

import "time"

// JobRootExitedDescendantsRunning is the typed condition a foreground exec
// result and a running job's status carry when the command's root process has
// exited but processes it started are still alive inside the job. It is not a
// terminal JobOutcome: the job is still running, and the descendants stay in
// the job (and are stopped if the job is cancelled).
const JobRootExitedDescendantsRunning = "root_exited_descendants_running"

// JobDescendant is one process still inside a job after its root exited.
// Image is the executable's base name, empty when it could not be read.
type JobDescendant struct {
	PID   uint32 `json:"pid"`
	Image string `json:"image,omitempty"`
}

// JobRootExitNotice is what a live job observed after its root exited while
// the rest of the group did not.
type JobRootExitNotice struct {
	RootExitCode int64           `json:"root_exit_code"`
	RootExitedAt time.Time       `json:"root_exited_at"`
	Descendants  []JobDescendant `json:"descendants"`
	// DescendantCount can exceed len(Descendants) when the listing is bounded.
	DescendantCount int `json:"descendant_count"`
}

// JobRootExitObserver is optionally implemented by a JobProcess that can name
// its surviving descendants. RootExitNotice reports false until the root has
// exited and while the group is already empty; it never blocks.
type JobRootExitObserver interface {
	RootExitNotice() (JobRootExitNotice, bool)
}
