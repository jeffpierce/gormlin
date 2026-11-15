package joboutput

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func outputFaultFixture(t *testing.T) (*homes.Homes, *Store, seam.JobRecord, seam.HostProcessIdentity) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	repo := jobs.NewStore(h, nil)
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 1, CreationToken: "t"}
	admission, err := repo.Admit(context.Background(), seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: "operation", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	return h, NewStore(h, objects.Store{Root: t.TempDir()}, repo, nil), admission.Job, owner
}

func TestOutputAppendErrorAfterWriteConfirmsSameChunk(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	failure := errors.New("synthetic post-write error")
	out.appendLine = func(rel string, line any) error {
		if err := h.Files.AppendJSONL(rel, line); err != nil {
			return err
		}
		return failure
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("retained output\n")
	capture.Offer(seam.JobStdout, data)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	coverage, err := capture.Finish(ctx, true)
	if err != nil || coverage.RetainedBytes != int64(len(data)) || coverage.DroppedBytes != 0 || coverage.UnobservedTail || hasOutputReason(coverage.LossReasons, lossUnconfirmed) {
		t.Fatalf("synced exact output was not confirmed: %+v %v", coverage, err)
	}
	page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: job.JobTarget})
	if err != nil || len(page.Parts) != 1 || string(page.Parts[0].Data) != string(data) {
		t.Fatalf("confirmed output changed: %+v %v", page, err)
	}
}

func TestOutputTornAttemptStaysUnknownAcrossReopen(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	started := make(chan struct{})
	out.appendLine = func(rel string, _ any) error {
		path, err := h.Files.Path(rel)
		if err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write([]byte(`{"start":`))
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		close(started)
		if err != nil {
			return err
		}
		return errors.New("synthetic torn write")
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	uncertain := []byte("uncertain bytes")
	capture.Offer(seam.JobStdout, uncertain)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("append did not start")
	}
	// This chunk is never sent to storage after the uncertain attempt.
	later := []byte("later bytes")
	capture.Offer(seam.JobStderr, later)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	coverage, err := capture.Finish(ctx, true)
	if err == nil || !coverage.UnobservedTail || !hasOutputReason(coverage.LossReasons, lossUnconfirmed) || coverage.DurableThrough != 0 || coverage.DroppedBytes != int64(len(later)) {
		t.Fatalf("uncertain bytes were reported as definite loss or success: %+v %v", coverage, err)
	}
	path, err := h.Files.Path(logPath(job.JobTarget))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	coldRepo := jobs.NewStore(reopened, nil)
	cold := NewStore(reopened, objects.Store{Root: t.TempDir()}, coldRepo, nil)
	page, err := cold.Read(ctx, seam.JobOutputQuery{JobTarget: job.JobTarget})
	if err != nil || !page.Coverage.UnobservedTail || !hasOutputReason(page.Coverage.LossReasons, lossUnconfirmed) || len(page.Parts) != 0 {
		t.Fatalf("cold read misreported unknown tail: %+v %v", page, err)
	}
	if _, err = cold.Open(ctx, job.JobTarget, owner); err == nil {
		t.Fatal("cold reopen permitted append over uncertain tail")
	}
	if _, err = capture.Finish(ctx, true); err == nil {
		t.Fatal("retry inferred success from a torn tail")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("uncertain evidence changed: %q %v", after, err)
	}
}

func TestOutputUnavailableAttemptResolvesWithoutReappend(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	var heldPath, originalPath string
	appends := 0
	out.appendLine = func(rel string, line any) error {
		appends++
		if err := h.Files.AppendJSONL(rel, line); err != nil {
			return err
		}
		var err error
		originalPath, err = h.Files.Path(rel)
		if err != nil {
			return err
		}
		heldPath = originalPath + ".synthetic-unavailable"
		if err = os.Rename(originalPath, heldPath); err != nil {
			return err
		}
		return errors.New("synthetic unavailable output after write")
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("one retained chunk")
	capture.Offer(seam.JobStdout, data)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := capture.Finish(ctx, true)
	if err == nil || !hasOutputReason(first.LossReasons, lossUnconfirmed) || first.DroppedBytes != 0 {
		t.Fatalf("missing attempt was not held: %+v %v", first, err)
	}
	if err = os.Rename(heldPath, originalPath); err != nil {
		t.Fatal(err)
	}
	final, err := capture.Finish(ctx, true)
	if err != nil || appends != 1 || final.RetainedBytes != int64(len(data)) || final.DroppedBytes != 0 || hasOutputReason(final.LossReasons, lossUnconfirmed) {
		t.Fatalf("exact retry did not settle the original attempt: appends=%d coverage=%+v err=%v", appends, final, err)
	}
	page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: job.JobTarget})
	if err != nil || len(page.Parts) != 1 || string(page.Parts[0].Data) != string(data) {
		t.Fatalf("settled output differs: %+v %v", page, err)
	}
}
