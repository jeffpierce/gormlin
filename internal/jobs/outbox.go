package jobs

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobResultOutbox = (*Store)(nil)

// The outbox holds the pending result of each detached job. It is in-process
// and rebuilt at start (RebuildOutbox) from the job files: a terminal job with
// a transferred waiter and no result_delivered_at is still owed to its parent.

func (s *Store) outboxRecord(id seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	r, ok := s.outbox[id]
	if !ok {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
	}
	return *r, nil
}

// ReadJobResultSource returns a pending result and the immutable producer of
// its job, for the conversation publisher.
func (s *Store) ReadJobResultSource(_ context.Context, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobProducer, error) {
	if resultID == "" {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, jobErr(seam.CodeJobInvalid, "job result identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.outboxRecord(resultID)
	if err != nil {
		return record, seam.JobProducer{}, err
	}
	b, err := s.load(record.Result.Source)
	if err != nil {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, err
	}
	return record, b.Record.Producer, nil
}

func (s *Store) ReadJobResult(_ context.Context, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	if resultID == "" {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outboxRecord(resultID)
}

func (s *Store) PendingJobResults(_ context.Context, limit int) ([]seam.JobResultOutboxRecord, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, jobErr(seam.CodeJobInvalid, "job result limit is outside the bounded range")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := make([]seam.JobResultOutboxRecord, 0)
	for _, r := range s.outbox {
		if r.State == seam.JobResultPending || r.State == seam.JobResultHeld {
			pending = append(pending, *r)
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

func (s *Store) RecordJobResultDelivery(_ context.Context, resultID seam.OpaqueID, _ int64, delivery seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	if resultID == "" || (delivery.State != seam.JobResultHeld && delivery.State != seam.JobResultEnrolled) || (delivery.State == seam.JobResultEnrolled && delivery.Publication == nil) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery is invalid")
	}
	if len(delivery.ReasonCode) > 256 || !utf8.ValidString(delivery.ReasonCode) || strings.ContainsAny(delivery.ReasonCode, "\r\n") {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery reason is outside the bounded form")
	}
	if delivery.Publication != nil && (delivery.Publication.ResultID != resultID || delivery.State != seam.JobResultEnrolled || !completePublication(delivery.Publication)) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication is incomplete or does not match the result")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.outbox[resultID]
	if !ok {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
	}
	if r.State == seam.JobResultEnrolled && delivery.State != seam.JobResultEnrolled {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "enrolled job result cannot return to held")
	}
	if delivery.State == seam.JobResultEnrolled {
		b, err := s.load(r.Result.Source)
		if err != nil {
			return seam.JobResultOutboxRecord{}, err
		}
		b.ResultDeliveredAt = now()
		if err := s.save(b); err != nil {
			return seam.JobResultOutboxRecord{}, err
		}
	}
	r.State, r.ReasonCode, r.Publication, r.UpdatedAt = delivery.State, delivery.ReasonCode, delivery.Publication, now()
	s.log.Info("job result delivery recorded", "result_id", resultID, "job_id", r.Result.Source.JobID,
		"state", delivery.State, "reason", delivery.ReasonCode)
	return *r, nil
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
