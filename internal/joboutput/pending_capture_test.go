package joboutput

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A job is admitted before its capture opens (the launch goroutine opens it
// moments later). An output query in that gap is a valid query for a job that
// exists and has produced nothing yet; it must not fail with ERR-JOB-MISSING.
func TestReadBetweenAdmissionAndCaptureOpenIsEmpty(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, log)
	out := NewStore(h, objects.Store{Root: t.TempDir()}, store, log)
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 1, CreationToken: "t"}
	adm, err := store.Admit(context.Background(), seam.JobStartIntent{Owner: owner,
		Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: "o1", ToolCallID: "t1", ConfigRevision: seam.ConfigRevisionString("1")}})
	if err != nil {
		t.Fatal(err)
	}
	page, err := out.Read(context.Background(), seam.JobOutputQuery{JobTarget: adm.Job.JobTarget, MaxBytes: 4096})
	if err != nil {
		t.Fatalf("read before the capture opened: %v; want an empty open page", err)
	}
	if len(page.Parts) != 0 || page.Coverage.Closed {
		t.Fatalf("page = %+v; want no parts and an open capture", page)
	}
}
