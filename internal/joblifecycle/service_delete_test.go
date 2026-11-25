package joblifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reenterDeleteSink struct {
	service *Service
	jobs    *jobfiles.Store
}

func (s reenterDeleteSink) Changed(seam.StateTopic, string, int64) {
	_ = s.service.RegisterDeleteGuard("unused", func(context.Context, jobfiles.Job) error { return nil })
	if finish, err := s.jobs.BeginOwnerOperation(context.Background(), "one"); err == nil {
		finish()
	}
}

func TestDeleteNotifiesAfterLifecycleAndIdentityUnlock(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "one", Kind: "dag", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.Register("dag", Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard("dag", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	jobs.SetStateChangeSink(reenterDeleteSink{svc, jobs})
	done := make(chan error, 1)
	go func() { done <- svc.Delete("one", "operator") }()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reentrant state sink blocked deletion")
	}
}

func TestDeleteRequiresVerifiedUnchangedEvidence(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	job := jobfiles.Job{ID: "one", Kind: "dag", State: jobfiles.StateDone, Title: "before"}
	if err = jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.Register(job.Kind, Uncached{}); err != nil {
		t.Fatal(err)
	}
	// A finished job of a kind with no check of its own deletes; a running one is refused (gormlin:189).
	if err = svc.Register("plain", Uncached{}); err != nil {
		t.Fatal(err)
	}
	for _, other := range []jobfiles.Job{{ID: "free", Kind: "plain", State: jobfiles.StateDone}, {ID: "live", Kind: "plain", State: jobfiles.StateRunning}} {
		if err = jobs.Write(other); err != nil {
			t.Fatal(err)
		}
	}
	if err = svc.Delete("free", "operator"); err != nil {
		t.Fatalf("finished job with no owner check was refused: %v", err)
	}
	if err = svc.Delete("live", "operator"); err == nil {
		t.Fatal("running job was deleted")
	}
	if err = svc.Archive(job.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	proofErr := errors.New("parent transcript unreadable")
	allow := false
	change := false
	if err = svc.RegisterDeleteGuard(job.Kind, func(_ context.Context, checked jobfiles.Job) error {
		if !allow {
			return proofErr
		}
		if change {
			checked.Title = "updated after proof"
			return jobs.Write(checked)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete(job.ID, "operator"); !errors.Is(err, proofErr) {
		t.Fatalf("unreadable proof cause was lost: %v", err)
	}
	if _, archived, err := jobs.ReadRetained(job.ID); err != nil || !archived {
		t.Fatalf("refused deletion did not preserve archived job: archived=%v, %v", archived, err)
	}
	allow, change = true, true
	if err = svc.Delete(job.ID, "operator"); err == nil {
		t.Fatal("deletion accepted evidence for an older envelope")
	}
	if retained, _, err := jobs.ReadRetained(job.ID); err != nil || retained.Title != "updated after proof" {
		t.Fatalf("concurrent update was lost: %+v, %v", retained, err)
	}
	change = false
	if err = svc.Delete(job.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := jobs.ReadRetained(job.ID); !jobfiles.IsMissing(err) {
		t.Fatalf("verified job remains: %v", err)
	}
}
