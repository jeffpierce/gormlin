package workexecution

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusingOutbox queues one result whose delivery write the store refuses with
// its own error: a *jobs.Error keeps its code and message in the error itself
// and unwraps to nothing when it carries no underlying cause.
type refusingOutbox struct {
	row seam.JobResultOutboxRecord
	err error
}

func (o *refusingOutbox) PendingJobResults(context.Context, int) ([]seam.JobResultOutboxRecord, error) {
	return []seam.JobResultOutboxRecord{o.row}, nil
}

func (o *refusingOutbox) RecordJobResultDelivery(context.Context, seam.OpaqueID, int64, seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	return seam.JobResultOutboxRecord{}, o.err
}

type publishingPublisher struct{ outbox *refusingOutbox }

func (p publishingPublisher) PublishJobResult(ctx context.Context, id seam.OpaqueID, _ uint64) (seam.JobResultPublication, error) {
	pub := seam.JobResultPublication{ResultID: id}
	_, err := p.outbox.RecordJobResultDelivery(ctx, id, 1, seam.JobResultDelivery{State: seam.JobResultEnrolled, Publication: &pub})
	return pub, &seam.JobResultRetentionError{Err: err}
}

// A delivery write refused by the job store logs the refusal that stopped it.
// Every store refusal is a *jobs.Error whose Unwrap is the underlying cause,
// which is absent for these guards, so a walk of the chain alone renders
// nothing; the ERROR must still name the code and message or it tells the
// operator only that something failed.
func TestRetentionErrorNamesTheRefusedCause(t *testing.T) {
	var logs bytes.Buffer
	outbox := &refusingOutbox{
		row: seam.JobResultOutboxRecord{ResultID: "job-result-1", Revision: 1,
			Result: seam.JobTerminalResult{Source: seam.JobTarget{JobID: "job-1"}}},
		err: &jobs.Error{Code: seam.CodeJobConflict, Message: "job result publication identity changed"},
	}
	e := &Executor{jobResults: outbox, jobPublisher: publishingPublisher{outbox},
		log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	e.wake.init()
	e.deliverJobResults(context.Background(), 1)

	var line string
	for _, candidate := range strings.Split(logs.String(), "\n") {
		if strings.Contains(candidate, "job result delivery retention incomplete") {
			line = candidate
		}
	}
	if line == "" {
		t.Fatalf("no retention ERROR was logged:\n%s", logs.String())
	}
	t.Logf("ERROR line: %s", line)
	if !strings.Contains(line, "ERR-JOB-CONFLICT: job result publication identity changed") {
		t.Fatalf("the ERROR does not name the refusal that stopped the record: %s", line)
	}
}
