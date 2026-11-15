package joblifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type reenterArchivedReviewer struct {
	Uncached
	svc  *Service
	jobs *jobfiles.Store
}

func (r reenterArchivedReviewer) ArchivedJobDeliveryReview(_ context.Context, job jobfiles.Job) (string, error) {
	if err := r.svc.Register("reentrant", Uncached{}); err != nil {
		return "", err
	}
	if _, _, err := r.jobs.ReadRetained(job.ID); err != nil {
		return "", err
	}
	return "Delivery unconfirmed", nil
}

func TestArchivedReviewRunsOutsideOwnerAndPlacementLocks(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "child", Kind: "child", State: jobfiles.StateDone, Cause: "original"}); err != nil {
		t.Fatal(err)
	}
	if err = jobs.Archive("child"); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.Register("child", reenterArchivedReviewer{svc: svc, jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	done := make(chan ArchivedPage, 1)
	errs := make(chan error, 1)
	go func() { page, err := svc.ListArchived(); done <- page; errs <- err }()
	select {
	case page := <-done:
		if err = <-errs; err != nil || len(page.Jobs) != 1 || page.Jobs[0].Cause != "original" || page.Jobs[0].DeliveryReview != "Delivery unconfirmed" {
			t.Fatalf("archive page %+v: %v", page, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("archive reviewer blocked on owner or placement lock")
	}
}
