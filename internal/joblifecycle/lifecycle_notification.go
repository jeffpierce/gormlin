package joblifecycle

import (
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// lifecycleNotificationOwner reserves the exact scope from the retained job
// before placement or deletion can have an effect. The reservation, mark and
// release must not block. mark retains dirty delivery after release; release
// is idempotent. Neither callback is invoked under lifecycle or Jobs locks.
// A potentially effective error or panic marks the scope and keeps the
// reservation through reconciliation; a proven no-effect abort releases it.
type lifecycleNotificationOwner interface {
	ReserveJobLifecycleNotification(job jobfiles.Job) (mark func(), release func(), err error)
}
type lifecycleNotification struct {
	job           jobfiles.Job
	mark, release func()
}

func reserveLifecycleNotification(sy Syncer, job jobfiles.Job, pending map[string]*lifecycleNotification) (*lifecycleNotification, bool, error) {
	owner, ok := sy.(lifecycleNotificationOwner)
	if previous := pending[job.ID]; previous != nil {
		if !ok || !reflect.DeepEqual(previous.job, job) {
			return nil, false, fmt.Errorf("job %s changed while its lifecycle notification remains unconfirmed; reconcile its original operation first", job.ID)
		}
		return previous, true, nil
	}
	if !ok {
		return nil, false, nil
	}
	if len(pending) >= seam.JobMaxRecords {
		return nil, false, fmt.Errorf("pending lifecycle notification bound reached; reconcile existing actions first")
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
