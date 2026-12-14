package jobs

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func latestStateFixture(t *testing.T) (*Store, seam.OpaqueID, seam.JobTarget, seam.JobResultOutboxRecord) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, log)
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	at := time.Now().UTC()
	result := seam.JobTerminalResult{Source: target, SourceReceiptID: "receipt", WaiterID: "waiter"}
	id := resultIdentity(result)
	row := seam.JobResultOutboxRecord{ResultID: id, Result: result, State: seam.JobResultPending, CreatedAt: at, UpdatedAt: at}
	b := body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobInterrupted, ReasonCode: "interrupted", CreatedAt: at, UpdatedAt: at}, Delivery: &row}
	if err = s.save(b); err != nil {
		t.Fatal(err)
	}
	queued := row
	s.outbox[id], s.outboxByJob[target] = &queued, id
	return s, id, target, row
}

// The caller's expected revision is only a hint: a stale one is recorded against the latest state.
func TestOutboxDeliveryWithStaleRevisionSucceeds(t *testing.T) {
	s, id, target, _ := latestStateFixture(t)
	got, err := s.RecordJobResultDelivery(context.Background(), id, 41, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "job_result_publication_held"})
	if err != nil {
		t.Fatalf("stale revision was refused: %v", err)
	}
	if got.State != seam.JobResultHeld || got.Revision != 1 {
		t.Fatalf("delivery not recorded once: %+v", got)
	}
	if _, queued := s.outboxByJob[target]; queued {
		t.Fatal("recorded result is still queued")
	}
}

// Two calls recording the same delivery for one result (a retry racing its own first attempt) both succeed
// and the retained record is written once.
func TestOutboxDeliveryRecordedTwiceConcurrentlyIsWrittenOnce(t *testing.T) {
	s, id, target, _ := latestStateFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(revision int64) {
			defer wg.Done()
			_, err := s.RecordJobResultDelivery(context.Background(), id, revision, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "job_result_delivery_unknown"})
			errs <- err
		}(int64(i))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !strings.Contains(err.Error(), "not found") {
			t.Fatalf("duplicate record was refused: %v", err)
		}
	}
	retained, err := s.loadRetained(target)
	if err != nil || retained.Delivery == nil || retained.Delivery.Revision != 1 {
		t.Fatalf("delivery written more than once: %+v %v", retained.Delivery, err)
	}
}

// The one guard that stays: a wake recorded as sent is not recorded as unsent, so it is not sent again.
func TestOutboxDeliveryDoesNotUnsendAnEnrolledWake(t *testing.T) {
	s, id, target, row := latestStateFixture(t)
	pub := &seam.JobResultPublication{ResultID: id, ReceiptID: "publication", Wake: seam.WakeAdmission{SchemaVersion: seam.WakeAdmissionSchema, WorkOriginID: "wake", CommandID: "command", OperationID: "operation", TraceID: "trace", ReceiptID: "wake-receipt", ProducerRevision: 1, WakeSequence: 1, Frame: seam.FrameCoordinate{FrameID: "frame"}}}
	if _, err := s.RecordJobResultDelivery(context.Background(), id, 0, seam.JobResultDelivery{State: seam.JobResultEnrolled, Publication: pub}); err != nil {
		t.Fatal(err)
	}
	stale := row // a queue row that still says pending, revision 0
	s.outbox[id], s.outboxByJob[target] = &stale, id
	got, err := s.RecordJobResultDelivery(context.Background(), id, 0, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "job_result_publication_held"})
	if err != nil || got.State != seam.JobResultEnrolled || got.Publication == nil || got.Publication.ReceiptID != pub.ReceiptID || s.outbox[id] != nil {
		t.Fatalf("stale wake was not retired with its original publication: %+v %v", got, err)
	}
	retained, err := s.loadRetained(target)
	if err != nil || retained.Delivery == nil || retained.Delivery.State != seam.JobResultEnrolled {
		t.Fatalf("retained delivery changed: %+v %v", retained.Delivery, err)
	}
}
