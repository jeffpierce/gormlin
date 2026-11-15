package joboutput

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedOutputReadFencesPlacementWithoutBlockingOtherJob(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	repo := jobs.NewStore(h, nil)
	out := NewStore(h, objects.Store{Root: t.TempDir()}, repo, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}
	create := func(name string) seam.JobRecord {
		admission, e := repo.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: seam.OpaqueID(name), ToolCallID: seam.OpaqueID("tool-" + name)}})
		if e != nil {
			t.Fatal(e)
		}
		return admission.Job
	}
	first, other := create("first"), create("other")
	content := []byte("token=abcdefghijklmnop\n")
	if err = h.Files.AppendJSONL(logPath(first.JobTarget), logLine{Start: 0, End: int64(len(content)), Source: seam.JobStdout, Data: content}); err != nil {
		t.Fatal(err)
	}
	coverage := seam.JobOutputCoverage{JobTarget: first.JobTarget, DurableThrough: int64(len(content)), RetainedBytes: int64(len(content)), ReservedBytes: int64(len(content)), ReservedChunks: 1, Closed: true, DrainComplete: true}
	if err = repo.RecordOutput(ctx, first.JobTarget, coverage); err != nil {
		t.Fatal(err)
	}
	for _, job := range []seam.JobRecord{first, other} {
		if _, err = repo.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: "launch_failed", NoProcessCreated: true}); err != nil {
			t.Fatal(err)
		}
	}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- out.readRetainedLog(ctx, first.JobTarget, true, func([]byte) error { close(entered); <-release; return nil })
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("output read did not enter")
	}
	if err = h.Jobs.Archive(string(first.JobID)); err == nil {
		close(release)
		<-done
		t.Fatal("archived a job during its retained output read")
	}
	if err = h.Jobs.Delete(string(first.JobID), "synthetic"); err == nil || !strings.Contains(err.Error(), "owner work") {
		close(release)
		<-done
		t.Fatalf("delete did not report active output ownership: %v", err)
	}
	otherDone := make(chan error, 1)
	go func() { otherDone <- h.Jobs.Archive(string(other.JobID)) }()
	select {
	case err = <-otherDone:
		if err != nil {
			close(release)
			<-done
			t.Fatalf("unrelated archive: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		<-done
		t.Fatal("one output read blocked unrelated job placement")
	}
	close(release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(first.JobID)); err != nil {
		t.Fatal(err)
	}
	page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: first.JobTarget})
	if err != nil || len(page.Parts) != 1 || strings.Contains(string(page.Parts[0].Data), "abcdefghijklmnop") || page.RedactedBytes == 0 {
		t.Fatalf("archived redacted output unavailable: %+v %v", page, err)
	}
	wrong := first.JobTarget
	wrong.JobAttemptID = "other-attempt"
	if _, err = out.Read(ctx, seam.JobOutputQuery{JobTarget: wrong}); err == nil {
		t.Fatal("output read accepted another job attempt")
	}
}

func TestOutputAppendFencesPlacementAndFinalization(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	ctx := context.Background()
	repo := out.jobs.(*jobs.Store)
	otherAdmission, err := repo.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: "other", ToolCallID: "other-tool"}})
	if err != nil {
		t.Fatal(err)
	}
	other := otherAdmission.Job
	if _, err = repo.Settle(ctx, other.JobTarget, owner, seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: "launch_failed", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	out.appendLine = func(rel string, line any) error { close(entered); <-release; return h.Files.AppendJSONL(rel, line) }
	capture, err := out.Open(ctx, job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	capture.Offer(seam.JobStdout, []byte("blocked output"))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("output append did not enter")
	}
	otherOutput := NewStore(h, objects.Store{Root: t.TempDir()}, repo, nil)
	if _, openErr := otherOutput.Open(ctx, job.JobTarget, owner); openErr == nil {
		close(release)
		t.Fatal("second Store opened the same live output capture")
	}
	if _, err = repo.Settle(ctx, job.JobTarget, owner, seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: "launch_failed", NoProcessCreated: true}); err != nil {
		close(release)
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(job.JobID)); err == nil {
		close(release)
		t.Fatal("archive passed active append")
	}
	if err = h.Jobs.Delete(string(job.JobID), "synthetic"); err == nil || !strings.Contains(err.Error(), "owner work") {
		close(release)
		t.Fatalf("delete did not report active append ownership: %v", err)
	}
	pin, err := h.Jobs.BeginFinalization(string(job.JobID))
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer pin.Close()
	if unlock, pinErr := pin.TryCommit(ctx); !errors.Is(pinErr, jobfiles.ErrFinalizationBusy) || unlock != nil {
		if unlock != nil {
			unlock()
		}
		close(release)
		t.Fatalf("finalization passed active append: %v", pinErr)
	}
	otherDone := make(chan error, 1)
	go func() { otherDone <- h.Jobs.Archive(string(other.JobID)) }()
	select {
	case err = <-otherDone:
		if err != nil {
			close(release)
			t.Fatalf("unrelated archive: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("stalled append blocked unrelated archive")
	}
	close(release)
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	coverage, err := capture.Finish(deadline, true)
	if err != nil || coverage.RetainedBytes != int64(len("blocked output")) {
		t.Fatalf("output finish: %+v %v", coverage, err)
	}
	if unlock, pinErr := pin.TryCommit(ctx); !errors.Is(pinErr, jobfiles.ErrFinalizationChanged) || unlock != nil {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("append end did not invalidate pin: %v", pinErr)
	}
	if err = h.Jobs.Archive(string(job.JobID)); err != nil {
		t.Fatalf("archive after final coverage: %v", err)
	}
}
