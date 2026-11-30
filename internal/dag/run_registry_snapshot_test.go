package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestStageRunRegistryRetainsExactBootRepairPreimage(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "held", Title: "fixture", CreatedAt: now()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateInterrupted, "older boot interruption"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	job, err = h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	stage, err := stageRunRegistry(context.Background(), h.Jobs)
	if err != nil {
		t.Fatal(err)
	}
	if !stage.bootRepairs["run"] || stage.envelopes["run"].UpdatedAt != job.UpdatedAt || stage.envelopes["run"].State != job.State || stage.runs["run"].State != "held" {
		t.Fatalf("staging lost the exact repair preimage: %+v", stage.envelopes["run"])
	}
	if stage.stamp != h.Jobs.RetainedStamp() {
		t.Fatal("staged inventory stamp changed")
	}
}
