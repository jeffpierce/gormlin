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

// An append that fails must not stop the chunks after it: they are appended
// and retained, the failed chunk is a publication_failed gap, one WARN with
// the cause is logged for the job, and finishing the capture is not refused.
func TestOutputFailedAppendDoesNotDropLaterOutput(t *testing.T) {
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
		t.Fatalf("a failed append held the capture: %v", err)
	}
	later := int64(len(third) + len(fourth))
	if coverage.RetainedBytes != later || coverage.DroppedBytes != int64(len(first)+len(second)) || !hasOutputReason(coverage.LossReasons, lossPublication) {
		t.Fatalf("later output was lost or the failed chunk was not a gap: %+v", coverage)
	}
	if calls != 4 {
		t.Fatalf("every chunk should be appended once (failed ones are never appended again): %d appends", calls)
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
		t.Fatalf("output after the failed chunks was not readable: %q (%+v)", got, page.Parts)
	}
	if n := strings.Count(buf.String(), "job output append failed"); n != 1 {
		t.Fatalf("want one WARN per job, got %d:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "level=WARN msg=\"job output append failed\"") || !strings.Contains(buf.String(), "synthetic torn write") {
		t.Fatalf("the cause must be logged:\n%s", buf.String())
	}
}
