package joblifecycle_test

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedKindPrincipalReaders(t *testing.T) {
	for _, tc := range []struct {
		name, kind, body string
		read             func(jobfiles.Job) (seam.OpaqueID, error)
	}{
		{"command", "command", `{"record":{"job_id":"one","job_attempt_id":"attempt","producer":{"principal_id":"p"}}}`, jobs.ArchivePrincipal},
		{"dag", "dag", `{"run_id":"one","principal":"p","endpoint":{"principal_id":"p"}}`, dag.ArchivePrincipal},
		{"goal", "goal", `{"principal_id":"p"}`, goals.ArchivePrincipal},
		{"child", "child", `{"admission":{"work_origin_id":"one","producer":{"principal_id":"p"}}}`, conversation.ArchivedChildPrincipal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := jobfiles.Job{ID: "one", Kind: tc.kind, State: jobfiles.StateDone, Body: []byte(tc.body)}
			principal, err := tc.read(job)
			if err != nil || principal != "p" {
				t.Fatalf("saved owner not read: %q %v", principal, err)
			}
			job.Body = []byte(`{}`)
			if _, err = tc.read(job); err == nil {
				t.Fatal("unknown owner was accepted")
			}
		})
	}
}
