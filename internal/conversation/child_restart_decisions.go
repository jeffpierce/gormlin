package conversation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nextRestartDecision discovers retained decisions in bounded pages and never
// replaces a qualified refusal with a synthesized restart interruption.
func (s *Store) nextRestartDecision(ctx context.Context, rec childOriginRecord, st *childState) (*ChildRestartCase, bool, bool, bool, error) {
	origin := rec.Admission.WorkOriginID
	refusals, err := s.retainedRefusals(ctx)
	if err != nil {
		return nil, false, false, false, err
	}
	after := ""
	hadDecision, finished, unfinished := false, false, false
	for {
		page, _, scanErr := s.scanRetainedWorkDecisions(ctx, origin, rec.Admission.Producer, after, 100)
		if scanErr != nil {
			return nil, false, false, false, scanErr
		}
		if page.AdmissionUnknown {
			return nil, false, false, false, RestartReviewError{fmt.Errorf("the child's legacy admission history needs reconciliation")}
		}
		finished, unfinished = finished || page.HasFinishedAdmission, unfinished || page.HasUnfinishedAdmission
		for _, item := range page.Sources {
			hadDecision = true
			refused, refusalErr := captureRefused(refusals, origin, item.Source)
			if refusalErr != nil {
				return nil, false, false, false, refusalErr
			}
			if refused {
				continue
			}
			var resultID seam.OpaqueID
			var retainedObservation seam.ChildResultObservation
			st.mu.Lock()
			for id, obs := range st.results {
				if obs.ChildWorkOriginID != origin || obs.Source.Kind != childSourceAdmission || obs.Source.ReceiptID != item.Source.ReceiptID {
					continue
				}
				if !reflect.DeepEqual(obs.Source, item.Source) || resultID != "" {
					st.mu.Unlock()
					return nil, false, false, false, fmt.Errorf("the retained child decision result identity is ambiguous")
				}
				resultID = id
				retainedObservation = obs
			}
			st.mu.Unlock()
			if resultID == "" {
				source := item.Source
				return &ChildRestartCase{Admission: rec.Admission, Delivery: rec.Delivery, Case: RestartDecision, Source: &source, ContinueOrigin: true}, true, finished, unfinished, nil
			}
			if settleErr := s.checkCapturedResultSettlement(retainedObservation); settleErr != nil {
				return nil, false, false, false, settleErr
			}
			// With no selected delivery route, the result is already retained for
			// review and does not need an invented parent operation.
			if rec.Delivery == nil {
				continue
			}
			observed, readErr := s.ClassifyRestartCandidate(ctx, ChildRestartCandidate{Origin: origin, ResultID: resultID})
			if readErr != nil {
				return nil, false, false, false, readErr
			}
			if observed.Case == RestartDelivered || observed.Case == RestartNoDelivery {
				continue
			}
			observed.ContinueOrigin = true
			return &observed, true, finished, unfinished, nil
		}
		if !page.HasMore {
			return nil, hadDecision, finished, unfinished, nil
		}
		if len(page.Sources) == 0 {
			return nil, false, false, false, fmt.Errorf("retained decision pagination did not advance")
		}
		after = page.Sources[len(page.Sources)-1].Key
	}
}
