package joblifecycle

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// DeleteFinished deletes a finished job wherever it lies, runs the kind's guards in unattended mode, keeps a running
// one, and writes its per-job lines at DEBUG without reading goal references (the sweep writes the pass receipt).
func TestDeleteFinishedIsTheUnattendedDeleteWithQuietReceipts(t *testing.T) {
	ctx := context.Background()
	f := newArchivedFixture(t)
	var logs bytes.Buffer
	f.svc.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	refsRead := 0
	f.svc.SetDeleteReferences(func(context.Context, jobfiles.Job) ([]string, error) { refsRead++; return nil, nil })
	if err := f.jobs.Write(jobfiles.Job{ID: "busy", Kind: "dag", State: jobfiles.StateRunning}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteFinished(ctx, "busy", "sweep"); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a running job = %v, want refused", err)
	}
	f.refuse = errors.New("its result is still owed")
	if err := f.svc.DeleteFinished(ctx, "one", "sweep"); !errors.Is(err, f.refuse) || !f.seen {
		t.Fatalf("the kind's unattended refusal did not stop the delete: %v seen=%v", err, f.seen)
	}
	f.refuse = nil
	if err := f.svc.DeleteFinished(ctx, "one", "sweep"); err != nil {
		t.Fatalf("an active finished job was not deleted: %v", err)
	}
	if _, _, err := f.jobs.ReadRetained("one"); !jobfiles.IsMissing(err) {
		t.Fatalf("the job is still there: %v", err)
	}
	out := logs.String()
	if refsRead != 0 || strings.Contains(out, "level=INFO msg=\"job deleted, references left\"") || strings.Contains(out, "level=INFO msg=\"job lifecycle action refused\"") ||
		!strings.Contains(out, "level=DEBUG msg=\"job deleted by a sweep\"") || !strings.Contains(out, "level=DEBUG msg=\"job lifecycle action refused\"") {
		t.Fatalf("per-job lines are not quiet (references read %d):\n%s", refsRead, out)
	}
}
