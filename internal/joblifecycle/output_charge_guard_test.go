package joblifecycle

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A command job's output accounting is not a reason to keep the job: the quota is counted from the retained jobs, so deleting one frees it.
func TestLifecycleDeleteIsNotHeldByChargedOutput(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	defer jobs.Close()
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	raw, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: target, Output: &seam.JobOutputCoverage{JobTarget: target, Closed: true, ReservedBytes: 1, ReservedChunks: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateDone, Body: raw}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.Register("command", Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard("command", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete("job", "operator"); err != nil {
		t.Fatalf("charged delete was held: %v", err)
	}
	if _, _, err = jobs.ReadRetained("job"); !jobfiles.IsMissing(err) {
		t.Fatalf("deleted job is still retained: %v", err)
	}
}
