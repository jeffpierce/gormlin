package joboutput

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A capture rewrites its job envelope when it opens, at its first chunk, at
// most once per coverageRecordEvery after that, and when it ends: not once per
// chunk. Nothing reads the envelope's coverage per chunk.
func TestCaptureEnvelopeWritesAreBounded(t *testing.T) {
	r := newCaptureRig(t)
	buf := &lockedBuffer{}
	repo := jobs.NewStore(r.h, slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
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

// What earlier jobs kept never costs a new job its output. A shared total of
// 256 MiB once did: with that much retained, every new command came back with
// empty output and a global_quota gap (gormlin_bugs:387). Here the retained
// jobs hold 320 MiB between them (more than that total) and a new capture
// keeps every byte.
func TestRetainedOutputNeverStarvesNewCapture(t *testing.T) {
	r := newCaptureRig(t)
	for i := 0; i < 40; i++ {
		r.retain(8 << 20)
	}
	target := r.admit()
	c, err := r.out.Open(context.Background(), target, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	const text = "main\n6f7ba56f7 the output a command printed\n"
	c.Offer(seam.JobStdout, []byte(text))
	cov, err := c.Finish(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if cov.RetainedBytes != int64(len(text)) || cov.DroppedBytes != 0 || len(cov.LossReasons) != 0 {
		t.Fatalf("a new job lost output to what old jobs retained: %+v", cov)
	}
	page, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target, MaxBytes: seam.JobOutputQueryBytes})
	if err != nil || len(page.Parts) != 1 || page.Parts[0].Gap || string(page.Parts[0].Data) != text {
		t.Fatalf("the retained output did not read back: %+v %v", page, err)
	}
	if strings.Contains(r.log.String(), "job output loss") {
		t.Fatalf("a loss was logged:\n%s", r.log.String())
	}
}
