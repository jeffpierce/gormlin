package joboutput

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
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

// An append that fails without a way to confirm it must not stop the chunks
// after it: they are appended and retained, the unknown chunk stays flagged,
// one WARN is logged for the job, and finishing the capture is not refused.
func TestOutputUnconfirmedAppendDoesNotDropLaterOutput(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	buf := &lockedBuffer{}
	out.log = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	calls := 0
	out.appendLine = func(rel string, line any) error {
		calls++
		if calls == 1 {
			path, err := h.Files.Path(rel)
			if err != nil {
				return err
			}
			if err = os.WriteFile(path, []byte(`{"start":`), 0o600); err != nil { // a torn write
				return err
			}
			return errors.New("synthetic torn write")
		}
		if calls == 2 {
			return errors.New("synthetic second failure")
		}
		return h.Files.AppendJSONL(rel, line)
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	first, second, third, fourth := []byte("first chunk"), []byte("second"), []byte("third chunk"), []byte("fourth")
	// Alternating pipes keep the chunks from merging in the queue.
	for _, p := range []struct {
		src  seam.JobOutputSource
		data []byte
	}{{seam.JobStdout, first}, {seam.JobStderr, second}, {seam.JobStdout, third}, {seam.JobStderr, fourth}} {
		capture.Offer(p.src, p.data)
		time.Sleep(20 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	coverage, err := capture.Finish(ctx, true)
	if err != nil {
		t.Fatalf("an unconfirmed append held the capture: %v", err)
	}
	later := int64(len(third) + len(fourth))
	if coverage.RetainedBytes != later || coverage.DroppedBytes != 0 || !hasOutputReason(coverage.LossReasons, lossUnconfirmed) || !coverage.UnobservedTail {
		t.Fatalf("later output was lost or the unknown chunk was not flagged: %+v", coverage)
	}
	if calls != 4 {
		t.Fatalf("every chunk should be appended once (the unknown ones are never appended again): %d appends", calls)
	}
	page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: job.JobTarget})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, part := range page.Parts {
		if !part.Gap {
			got = append(got, part.Data...)
		}
	}
	if string(got) != string(third)+string(fourth) {
		t.Fatalf("output after the unknown chunks was not readable: %q (%+v)", got, page.Parts)
	}
	if n := strings.Count(buf.String(), "job output append unconfirmed"); n != 1 {
		t.Fatalf("want one WARN per job, got %d:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "level=WARN msg=\"job output append unconfirmed\"") || !strings.Contains(buf.String(), "job output readback finished") {
		t.Fatalf("the cause and the readback result must be logged:\n%s", buf.String())
	}
}

// A chunk that cannot be read back is never appended again and never holds the
// job: finishing succeeds with the chunk flagged, and nothing else is written.
func TestOutputUnavailableAttemptDoesNotHoldFinish(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	var heldPath string
	appends := 0
	out.appendLine = func(rel string, line any) error {
		appends++
		if err := h.Files.AppendJSONL(rel, line); err != nil {
			return err
		}
		original, err := h.Files.Path(rel)
		if err != nil {
			return err
		}
		heldPath = original + ".synthetic-unavailable"
		if err = os.Rename(original, heldPath); err != nil {
			return err
		}
		return errors.New("synthetic unavailable output after write")
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	capture.Offer(seam.JobStdout, []byte("one retained chunk"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	coverage, err := capture.Finish(ctx, true)
	if err != nil || appends != 1 || !hasOutputReason(coverage.LossReasons, lossUnconfirmed) || !coverage.UnobservedTail || coverage.DroppedBytes != 0 {
		t.Fatalf("an unreadable attempt held or lost the capture: appends=%d %+v %v", appends, coverage, err)
	}
	if _, statErr := os.Stat(heldPath); statErr != nil {
		t.Fatalf("the held log must be left as it was: %v", statErr)
	}
}
