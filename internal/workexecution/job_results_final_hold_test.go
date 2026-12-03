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
func (o *claimedOutbox) EvaluateHeldJobResult(context.Context, seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobResultParentStatus, error) {
	return o.row, seam.JobResultParentStatus{State: seam.JobResultParentActive}, nil
}
func (o *claimedOutbox) RecordJobResultDelivery(_ context.Context, _ seam.OpaqueID, _ int64, d seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	o.recorded = append(o.recorded, d)
	o.row.State, o.row.ReasonCode = d.State, d.ReasonCode
	return o.row, nil
}

type claimedPublisher struct {
	err   error
	calls *int
}

func (p claimedPublisher) PublishJobResult(context.Context, seam.OpaqueID, uint64) (seam.JobResultPublication, error) {
	if p.calls != nil {
		*p.calls++
	}
	return seam.JobResultPublication{}, p.err
}

func uncertainWake() error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The result wake was claimed; inspect the conversation before retrying.",
		UnderlyingCause: seam.UnderlyingCause{Type: "job_result_delivery_unknown"}}
}

// An uncertain wake stays actionable while the parent is active, but recovery must never publish it again.
func TestClaimedJobResultIsHeldForReviewWithoutRedelivery(t *testing.T) {
	var logs bytes.Buffer
	publishCalls := 0
	outbox := &claimedOutbox{row: seam.JobResultOutboxRecord{ResultID: "r1", State: seam.JobResultPending}}
	e := &Executor{jobResults: outbox, jobPublisher: claimedPublisher{err: uncertainWake(), calls: &publishCalls}, log: slog.New(slog.NewTextHandler(&logs, nil))}
	e.wake.init()

	if held := e.deliverJobResults(context.Background(), 1); held {
		t.Fatal("a final hold with an active parent armed a retry; nothing time can change is owed")
	}
	if publishCalls != 1 {
		t.Fatalf("initial publish calls = %d, want 1", publishCalls)
	}
	if len(outbox.recorded) != 1 || outbox.recorded[0].ReasonCode != "job_result_delivery_unknown" {
		t.Fatalf("recorded = %+v", outbox.recorded)
	}
	if n := strings.Count(logs.String(), "job result delivery held for review"); n != 1 || !strings.Contains(logs.String(), "cause=\"code=ERR-ROUTE-UNAVAILABLE cause=job_result_delivery_unknown") {
		t.Fatalf("want one WARN with the cause, got %d:\n%s", n, logs.String())
	}

	if !strings.Contains(logs.String(), "operator_action=") || !strings.Contains(logs.String(), "Deliver it to the chat or dismiss it in Jobs") {
		t.Fatalf("actionable hold omitted the resolution path: %s", logs.String())
	}

	// Another pass over the same held row logs nothing new.
	logs.Reset()
	e.deliverJobResults(context.Background(), 1)
	if strings.Contains(logs.String(), "held for review") || strings.Contains(logs.String(), "delivery observed") {
		t.Fatalf("second pass logged again:\n%s", logs.String())
	}
	if publishCalls != 1 || len(outbox.recorded) != 1 {
		t.Fatalf("final hold was redelivered: publishes=%d recorded=%+v", publishCalls, outbox.recorded)
	}
}
