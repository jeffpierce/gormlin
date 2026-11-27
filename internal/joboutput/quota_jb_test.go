package joboutput

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainOpen leaves a command job whose capture never closed (its process died
// with the previous Gormlin) and a log of the given lines, as such a run does.
func (r *quotaRig) retainOpen(lines ...string) {
	t := r.admit()
	if err := r.repo.RecordOutput(context.Background(), t, seam.JobOutputCoverage{JobTarget: t}); err != nil {
		r.t.Fatal(err)
	}
	var at int64
	for _, data := range lines {
		line := logLine{Start: at, End: at + int64(len(data)), Source: seam.JobStdout, Data: []byte(data)}
		at = line.End
		if err := r.h.Files.AppendJSONL(logPath(t), line); err != nil {
			r.t.Fatal(err)
		}
	}
}

// The reading finishes, and says so, while writers of other kinds keep
// rewriting envelopes the whole time. Closed captures are counted from their
// job file without opening their logs; only a capture that never closed has its
// log read.
func TestQuotaReadingFinishesUnderConcurrentWritesAndLogs(t *testing.T) {
	r := newQuotaRig(t)
	for i := 0; i < 80; i++ {
		r.retain(100)
	}
	r.retainOpen("hello", "world!")
	var stop atomic.Bool
	var writers sync.WaitGroup
	for w := 0; w < 3; w++ {
		writers.Add(1)
		go func(w int) {
			defer writers.Done()
			for n := 0; !stop.Load(); n++ {
				body, _ := json.Marshal(map[string]int{"n": n}) // a different body each time: a real write
				now := time.Now().UTC()
				_ = r.h.Jobs.Write(jobfiles.Job{ID: fmt.Sprintf("goal-%d", w), Kind: "goal", State: "running", CreatedAt: now, UpdatedAt: now, Body: body})
			}
		}(w)
	}
	done := make(chan error, 1)
	go func() { done <- r.out.EstablishQuota(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the quota reading did not finish while other kinds were being written")
	}
	stop.Store(true)
	writers.Wait()
	logs := r.log.String()
	for _, want := range []string{"job output quota reading started", "job output quota established", "counted_from_job_file=80", "logs_read=1", "log_lines=2"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in:\n%s", want, logs)
		}
	}
	if b, c := r.reserved(); b != 80*100+11 || c != 80+2 {
		t.Fatalf("reserved = %d bytes %d chunks; want 8011 / 82", b, c)
	}
}

// A second reading for the same authority is not started, and says why.
func TestQuotaReadingSkipIsLogged(t *testing.T) {
	r := newQuotaRig(t)
	r.retain(10)
	if err := r.out.EstablishQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.out.EstablishQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.log.String(), `msg="job output quota reading skipped"`) || !strings.Contains(r.log.String(), "cause=already_established") {
		t.Fatalf("a skipped reading was not logged:\n%s", r.log.String())
	}
	if b, c := r.reserved(); b != 10 || c != 1 {
		t.Fatalf("the skipped reading changed the total: %d/%d", b, c)
	}
}

// A capture rewrites its job envelope when it opens, at its first chunk, at
// most once per coverageRecordEvery after that, and when it ends: not once per
// chunk. Nothing reads the envelope's coverage per chunk.
func TestCaptureEnvelopeWritesAreBounded(t *testing.T) {
	r := newQuotaRig(t)
	buf := &lockedBuffer{}
	repo := jobs.NewStore(r.h, slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	// Counted at the recorder: the store no longer logs a line per coverage write.
	counted := &countingRecorder{Store: repo}
	out := NewStore(r.h, objects.Store{}, counted, nil)
	r.repo = repo
	target := r.admit()
	c, err := out.Open(context.Background(), target, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	const chunks = 120
	for i := 0; i < chunks; i++ {
		src := seam.JobStdout
		if i%2 == 1 {
			src = seam.JobStderr
		}
		c.Offer(src, []byte("line of output\n"))
		time.Sleep(time.Millisecond)
	}
	cov, err := c.Finish(context.Background(), true)
	if err != nil || cov.RetainedBytes != chunks*15 || cov.DroppedBytes != 0 {
		t.Fatalf("output was lost: %+v %v", cov, err)
	}
	writes := int(counted.n.Load())
	limit := 3 + int(time.Since(began)/coverageRecordEvery) + 1
	if writes > limit || writes < 3 {
		t.Fatalf("%d envelope writes for %d chunks; want open + first chunk + final, at most %d:\n%s", writes, chunks, limit, buf.String())
	}
	page, err := out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target})
	if err != nil || page.Coverage.RetainedBytes != chunks*15 || !page.Coverage.Closed {
		t.Fatalf("final coverage was not recorded: %+v %v", page.Coverage, err)
	}
}

// countingRecorder counts the coverage writes a capture asks the job store for.
type countingRecorder struct {
	*jobs.Store
	n atomic.Int64
}

func (c *countingRecorder) RecordOutput(ctx context.Context, target seam.JobTarget, coverage seam.JobOutputCoverage) error {
	c.n.Add(1)
	return c.Store.RecordOutput(ctx, target, coverage)
}
