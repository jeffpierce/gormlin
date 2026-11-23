package workexecution

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type claimedOutbox struct {
	row      seam.JobResultOutboxRecord
	recorded []seam.JobResultDelivery
}

func (o *claimedOutbox) PendingJobResults(context.Context, int) ([]seam.JobResultOutboxRecord, error) {
	return []seam.JobResultOutboxRecord{o.row}, nil
}
func (o *claimedOutbox) QueuedJobResults(ctx context.Context, n int) ([]seam.JobResultOutboxRecord, error) {
	return o.PendingJobResults(ctx, n)
}
func (o *claimedOutbox) ReadJobResult(context.Context, seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	return o.row, nil
}
func (o *claimedOutbox) RecordJobResultDelivery(_ context.Context, _ seam.OpaqueID, _ int64, d seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	o.recorded = append(o.recorded, d)
	o.row.State, o.row.ReasonCode = d.State, d.ReasonCode
	return o.row, nil
}

type claimedPublisher struct{ err error }

func (p claimedPublisher) PublishJobResult(context.Context, seam.OpaqueID, uint64) (seam.JobResultPublication, error) {
	return seam.JobResultPublication{}, p.err
}

func uncertainWake() error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The result wake was claimed; inspect the conversation before retrying.",
		UnderlyingCause: seam.UnderlyingCause{Type: "job_result_delivery_unknown"}}
}

// A result whose wake was claimed is held once, with its cause, and no retry is armed: the retry that fired
// every minute re-queued it, failed the same way and rewrote the job file each time.
func TestClaimedJobResultIsHeldOnceAndNotRetried(t *testing.T) {
	var logs bytes.Buffer
	outbox := &claimedOutbox{row: seam.JobResultOutboxRecord{ResultID: "r1", State: seam.JobResultPending}}
	e := &Executor{jobResults: outbox, jobPublisher: claimedPublisher{err: uncertainWake()}, log: slog.New(slog.NewTextHandler(&logs, nil))}
	e.wake.init()

	if held := e.deliverJobResults(context.Background(), 1); held {
		t.Fatal("a claimed wake asked for a retry")
	}
	if !e.retry.next().IsZero() {
		t.Fatalf("a retry was armed at %v", e.retry.next())
	}
	if len(outbox.recorded) != 1 || outbox.recorded[0].ReasonCode != "job_result_delivery_unknown" {
		t.Fatalf("recorded = %+v", outbox.recorded)
	}
	if n := strings.Count(logs.String(), "job result delivery held for review"); n != 1 || !strings.Contains(logs.String(), "cause=\"code=ERR-ROUTE-UNAVAILABLE cause=job_result_delivery_unknown") {
		t.Fatalf("want one WARN with the cause, got %d:\n%s", n, logs.String())
	}

	// Another pass over the same held row logs nothing new.
	logs.Reset()
	e.deliverJobResults(context.Background(), 1)
	if strings.Contains(logs.String(), "held for review") || strings.Contains(logs.String(), "delivery observed") {
		t.Fatalf("second pass logged again:\n%s", logs.String())
	}
	if !e.retry.next().IsZero() {
		t.Fatal("second pass armed a retry")
	}
}
