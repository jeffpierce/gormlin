package joblifecycle

import (
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// lifecycleNotificationOwner reserves the exact scope from the retained job
// before placement or deletion can have an effect. The reservation, mark and
// release must not block. mark retains dirty delivery after release; release
// is idempotent. Neither callback is invoked under lifecycle or Jobs locks.
// A potentially effective error or panic marks the scope and keeps the
// reservation until the next attempt on that job finishes; a proven no-effect
// abort releases it.
type lifecycleNotificationOwner interface {
	ReserveJobLifecycleNotification(job jobfiles.Job) (mark func(), release func(), err error)
}
type lifecycleNotification struct {
	job           jobfiles.Job
	mark, release func()
}

// An earlier attempt on this job that was cut short keeps its reservation. The next attempt reuses it
// whatever the job looks like now: the scope belongs to the job's command, which does not change, and the
// attempt that finishes marks and releases it. The job's current state is what the attempt acts on.
func (s *Service) reserveLifecycleNotification(sy Syncer, job jobfiles.Job, pending map[string]*lifecycleNotification) (*lifecycleNotification, bool, error) {
	owner, ok := sy.(lifecycleNotificationOwner)
	if previous := pending[job.ID]; previous != nil {
		if !reflect.DeepEqual(previous.job, job) {
			s.logLater("job lifecycle retry: job changed since the unfinished attempt; continuing with its current state", "module", "jobs", "job_id", job.ID, "kind", job.Kind)
			previous.job = job
		}
		return previous, true, nil
	}
	if !ok {
		return nil, false, nil
	}
	mark, release, err := owner.ReserveJobLifecycleNotification(job)
	if err != nil {
		if release != nil {
			return &lifecycleNotification{release: release}, false, err
		}
		return nil, false, err
	}
	if mark == nil || release == nil {
		if release != nil {
			return &lifecycleNotification{release: release}, false, fmt.Errorf("job %s owner returned an incomplete lifecycle notification reservation", job.ID)
		}
		return nil, false, fmt.Errorf("job %s owner returned an incomplete lifecycle notification reservation", job.ID)
	}
	notice := &lifecycleNotification{job: job, mark: mark, release: release}
	pending[job.ID] = notice
	return notice, false, nil
}
