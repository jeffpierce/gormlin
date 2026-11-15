package jobs

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobResultOutbox = (*Store)(nil)

// The bounded in-process queue is refilled from retained job delivery records.
// Parent transcript evidence is checked outside the job store lock; unreadable
// parents stay retained and are reconsidered on later scans.

func (s *Store) outboxRecord(id seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	r, ok := s.outbox[id]
	if !ok {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
	}
	return *r, nil
}

// retainedOutboxRow revalidates a wrapper-local queue projection against the
// durable job before exposing it to a publisher. Caller holds s.mu.
func (s *Store) retainedOutboxRow(row seam.JobResultOutboxRecord) (body, seam.JobResultOutboxRecord, error) {
	b, err := s.loadRetained(row.Result.Source)
	if err != nil {
		return body{}, seam.JobResultOutboxRecord{}, err
	}
	if b.Delivery == nil || b.Delivery.ResultID != row.ResultID || !reflect.DeepEqual(b.Delivery.Result, row.Result) {
		return body{}, seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "retained job result changed; refresh and reconcile its exact delivery")
	}
	current := *b.Delivery
	// An enrolled receipt from a previous host remains subject to transcript
	// reconciliation; the queue may retry that exact receipt, not invent one.
	if current.State == seam.JobResultEnrolled && b.DeliveryEpoch != s.deliveryEpoch &&
		row.State == seam.JobResultPending && row.Revision == current.Revision && reflect.DeepEqual(row.Publication, current.Publication) {
		current.State = seam.JobResultPending
	}
	return b, current, nil
}

// ReadJobResultSource returns a pending result and the immutable producer of
// its job, for the conversation publisher.
func (s *Store) ReadJobResultSource(_ context.Context, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobProducer, bool, error) {
	if resultID == "" {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, false, jobErr(seam.CodeJobInvalid, "job result identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.outboxRecord(resultID)
	if err != nil {
		return record, seam.JobProducer{}, false, err
	}
	b, record, err := s.retainedOutboxRow(record)
	if err != nil {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, false, err
	}
	*s.outbox[resultID] = record
	return record, b.Record.Producer, b.SourceQualified, nil
}

func (s *Store) ReadJobResult(_ context.Context, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	if resultID == "" {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result identity is invalid")
	}
	s.mu.Lock()
	if record, err := s.outboxRecord(resultID); err == nil {
		_, current, err := s.retainedOutboxRow(record)
		if err == nil {
			*s.outbox[resultID] = current
		}
		s.mu.Unlock()
		return current, err
	}
	s.mu.Unlock()
	all, err := s.retainedDeliveryBodies()
	if err != nil {
		return seam.JobResultOutboxRecord{}, err
	}
	for _, b := range all {
		if b.Delivery != nil && b.Delivery.ResultID == resultID {
			return *b.Delivery, nil
		}
	}
	return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
}

func (s *Store) PendingJobResults(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, jobErr(seam.CodeJobInvalid, "job result limit is outside the bounded range")
	}
	if _, err := s.refillOutbox(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := make([]seam.JobResultOutboxRecord, 0)
	for _, r := range s.outbox {
		_, current, err := s.retainedOutboxRow(*r)
		if err != nil {
			return nil, err
		}
		*r = current
		if current.State == seam.JobResultPending || current.State == seam.JobResultHeld {
			pending = append(pending, current)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].UpdatedAt.Equal(pending[j].UpdatedAt) {
			return pending[i].UpdatedAt.Before(pending[j].UpdatedAt)
		}
		return pending[i].ResultID < pending[j].ResultID
	})
	if len(pending) > limit {
		pending = pending[:limit]
	}
	return pending, nil
}

func (s *Store) RecordJobResultDelivery(ctx context.Context, resultID seam.OpaqueID, expectedRevision int64, delivery seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	if resultID == "" || (delivery.State != seam.JobResultHeld && delivery.State != seam.JobResultEnrolled) || (delivery.State == seam.JobResultEnrolled && delivery.Publication == nil) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery is invalid")
	}
	if len(delivery.ReasonCode) > 256 || !utf8.ValidString(delivery.ReasonCode) || strings.ContainsAny(delivery.ReasonCode, "\r\n") {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery reason is outside the bounded form")
	}
	if delivery.Publication != nil && (delivery.Publication.ResultID != resultID || !completePublication(delivery.Publication)) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication is incomplete or does not match the result")
	}
	s.mu.Lock()
	r, ok := s.outbox[resultID]
	if !ok {
		s.mu.Unlock()
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
	}
	snapshot := *r
	s.mu.Unlock()
	finish, err := s.beginMutation(ctx, snapshot.Result.Source.JobID)
	if err != nil {
		return seam.JobResultOutboxRecord{}, err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	r, ok = s.outbox[resultID]
	if !ok || !reflect.DeepEqual(*r, snapshot) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result changed while delivery was being recorded; refresh and reconcile its exact receipt")
	}
	if r.Revision != expectedRevision {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result delivery revision changed; refresh and reconcile its exact receipt")
	}
	// A prior receipt is immutable evidence, including when the current
	// delivery becomes uncertain. Never replace or erase it during recovery.
	if r.Publication != nil {
		if delivery.Publication == nil && delivery.State == seam.JobResultHeld {
			delivery.Publication = r.Publication
		} else if !reflect.DeepEqual(r.Publication, delivery.Publication) {
			return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication identity changed")
		}
	}
	if r.State == seam.JobResultEnrolled && delivery.State != seam.JobResultEnrolled {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "enrolled job result cannot return to held")
	}
	b, current, err := s.retainedOutboxRow(*r)
	if err != nil {
		return seam.JobResultOutboxRecord{}, err
	}
	if !reflect.DeepEqual(current, *r) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "retained job result changed; refresh and reconcile its exact delivery")
	}
	next := *r
	next.State, next.ReasonCode, next.Publication, next.UpdatedAt = delivery.State, delivery.ReasonCode, delivery.Publication, now()
	next.Revision++
	b.Delivery = &next
	if delivery.State == seam.JobResultEnrolled {
		b.DeliveryEpoch = s.deliveryEpoch
	} else {
		b.DeliveryEpoch = ""
	}
	if err := s.saveMutation(b); err != nil {
		return seam.JobResultOutboxRecord{}, err
	}
	*r = next
	jobID := r.Result.Source.JobID
	s.afterMutation(func() {
		s.log.Info("job result delivery recorded", "result_id", resultID, "job_id", jobID,
			"state", delivery.State, "reason", delivery.ReasonCode)
	})
	if delivery.State == seam.JobResultHeld || delivery.State == seam.JobResultEnrolled {
		// The durable record remains inspectable; free the bounded queue slot.
		// A held parent retries later; enrollment is reconciled after restart.
		delete(s.outbox, resultID)
		delete(s.outboxByJob, r.Result.Source)
	}
	return next, nil
}

func completePublication(publication *seam.JobResultPublication) bool {
	if publication == nil || publication.ResultID == "" || publication.ReceiptID == "" {
		return false
	}
	wake := publication.Wake
	return wake.SchemaVersion == seam.WakeAdmissionSchema && wake.WorkOriginID != "" &&
		wake.CommandID != "" && wake.OperationID != "" && wake.TraceID != "" &&
		wake.ReceiptID != "" && wake.ProducerRevision > 0 && wake.WakeSequence > 0 &&
		wake.Frame.FrameID != ""
}
