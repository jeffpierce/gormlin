package joboutput

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Observed 2026-12-04: a foreground exec came back output_state "lost" with
// about 70 queue_overflow spans. A pipe reader offers output as fast as the
// process writes it; each retained chunk costs the publisher an open, a torn
// tail check, a write and a close of the job log. When the command printed
// faster than that, Offer found the 256 KiB queue full and dropped the chunk.
// This reproduces it with a publisher that takes a few milliseconds per chunk.
func TestOfferBacksPressureInsteadOfDroppingWhenPublisherIsSlow(t *testing.T) {
	h, out, job, owner := outputFaultFixture(t)
	out.appendLine = func(rel string, line any) error {
		time.Sleep(3 * time.Millisecond)
		return h.Files.AppendJSONL(rel, line)
	}
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	const total = 1 << 20
	want := make([]byte, 0, total)
	for i := 0; len(want) < total; i++ {
		want = append(want, []byte("line of build output number ")...)
		want = append(want, byte('0'+i%10), '\n')
	}
	want = want[:total]
	for at := 0; at < len(want); at += seam.JobOutputChunkBytes {
		capture.Offer(seam.JobStdout, want[at:min(at+seam.JobOutputChunkBytes, len(want))])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	coverage, err := capture.Finish(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if coverage.DroppedBytes != 0 || coverage.RetainedBytes != total || len(coverage.LossReasons) != 0 {
		t.Fatalf("slow publisher lost output: dropped=%d retained=%d reasons=%v", coverage.DroppedBytes, coverage.RetainedBytes, coverage.LossReasons)
	}
	var got bytes.Buffer
	for cursor := int64(0); ; {
		page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: job.JobTarget, Cursor: cursor, MaxBytes: seam.JobOutputQueryBytes})
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range page.Parts {
			if part.Gap {
				t.Fatalf("gap %d-%d reason %s", part.Start, part.End, part.GapReason)
			}
			got.Write(part.Data)
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("retained %d bytes differ from the %d offered", got.Len(), len(want))
	}
}
