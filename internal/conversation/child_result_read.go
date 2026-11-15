package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readChildResult returns a captured result of this process for the producer
// that owns it. Results are held in memory.
func readChildResult(_ context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	var out seam.ChildResultObservation
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(producer.store); err != nil {
		return out, err
	}
	root, err := producer.store.childCapturePendingRoot()
	if err != nil {
		return out, err
	}
	if err = checkPendingChildCaptureResult(root, resultID); err != nil {
		return out, err
	}
	st, err := producer.store.children()
	if err != nil {
		return out, err
	}
	st.mu.Lock()
	out, ok := st.results[resultID]
	st.mu.Unlock()
	if err = checkPendingChildCaptureResult(root, resultID); err != nil {
		return seam.ChildResultObservation{}, err
	}
	if !ok {
		return seam.ChildResultObservation{}, conversationMissing("child_result_missing")
	}
	if out.SchemaVersion != seam.ChildResultSchema || out.ResultID != resultID || out.Producer != producer.identity {
		return seam.ChildResultObservation{}, admissionProtocol("result_association", "The child result observation association is invalid.")
	}
	return out, nil
}

func (s *Store) ReadChildResult(ctx context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	if producer == nil {
		return seam.ChildResultObservation{}, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultObservation{}, err
	}
	out, err := readChildResult(ctx, producer, resultID)
	if err == nil {
		err = s.verifyHistoricalAdmissionDecision(ctx, producer, out)
	}
	if err == nil {
		s.log.Debug("conversation.child.result_read", "module", "conversation", "result_id", out.ResultID, "receipt_id", out.ReceiptID, "child_origin_id", out.ChildWorkOriginID, "source_receipt_id", out.Source.ReceiptID, "outcome", out.Outcome)
	}
	return out, err
}

// ReadPendingChildResults lists captured results without a settled disposition,
// including legacy publications whose parent delivery remains unconfirmed.
func (s *Store) ReadPendingChildResults(ctx context.Context, producer *WorkProducer, afterSequence int64, limit int) (seam.PendingChildResultPage, error) {
	var out seam.PendingChildResultPage
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	if afterSequence < 0 || limit < 0 || limit > 100 {
		return out, admissionProtocol("result_page_bounds", "Child result page bounds are invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return out, err
	}
	if err = checkPendingChildCapturesForProducer(root, producer.identity); err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	if err = s.prepareChildResultSequence(ctx, st); err != nil {
		return out, err
	}
	st.mu.Lock()
	var pending []seam.ChildResultObservation
	legacy := make(map[seam.OpaqueID]seam.ChildResultPublication)
	for id, r := range st.results {
		if _, archivedRecovery := st.recoveredOrigins[r.ChildWorkOriginID]; archivedRecovery {
			continue
		}
		published := childPublicationSettled(st, id)
		quiet, recordedQuiet := st.quiet[id]
		if !published && (!recordedQuiet || quiet.HookPending) && r.Producer == producer.identity && r.ResultSequence > afterSequence {
			pending = append(pending, r)
			if pub, ok := st.published[id]; ok {
				if _, progressing := st.progress[id]; !progressing {
					legacy[id] = pub
				}
			}
		}
	}
	st.mu.Unlock()
	filtered := pending[:0]
	for _, obs := range pending {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if pub, ok := legacy[obs.ResultID]; ok {
			confirmed, proofErr := s.legacyChildPublicationDelivered(ctx, obs, pub)
			if proofErr == nil && confirmed {
				continue
			}
		}
		filtered = append(filtered, obs)
	}
	pending = filtered
	sort.Slice(pending, func(a, b int) bool { return pending[a].ResultSequence < pending[b].ResultSequence })
	out.HasMore = len(pending) > limit
	if out.HasMore {
		pending = pending[:limit]
	}
	out.Results = make([]seam.ChildResultObservation, 0, len(pending))
	total := 0
	for _, obs := range pending {
		raw, _ := json.Marshal(obs)
		total += len(raw)
		if total > 16<<20 {
			return out, admissionProtocol("result_page_bounds", "The pending child result page exceeds its bound.")
		}
		out.Results = append(out.Results, obs)
	}
	out.ThroughSequence = afterSequence
	if len(out.Results) > 0 {
		out.ThroughSequence = out.Results[len(out.Results)-1].ResultSequence
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if err = checkPendingChildCapturesForProducer(root, producer.identity); err != nil {
		return seam.PendingChildResultPage{}, err
	}
	s.log.Info("conversation.child.results_pending", "module", "conversation", "after_sequence", afterSequence, "through_sequence", out.ThroughSequence, "count", len(out.Results), "has_more", out.HasMore)
	return out, nil
}
