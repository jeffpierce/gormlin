package conversation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nextRestartResult finds retained provider outcomes without resuming work or
// inventing a result for an unfinished or ambiguous admission.
func (s *Store) nextRestartResult(ctx context.Context, rec childOriginRecord, st *childState) (*ChildRestartCase, bool, error) {
	origin := rec.Admission.WorkOriginID
	refusals, err := s.retainedRefusals(ctx)
	if err != nil {
		return nil, false, err
	}
	after, hadResult := "", false
	var version uint64
	haveVersion := false
	for {
		page, epoch, scanErr := s.scanRetainedWorkResults(ctx, origin, rec.Admission.Producer, after, 100)
		if scanErr != nil {
			return nil, false, scanErr
		}
		if haveVersion && version != epoch {
			return nil, false, fmt.Errorf("child result history changed during restart discovery")
		}
		version = epoch
		haveVersion = true
		for _, item := range page.Sources {
			source := item.Source.Source
			hadResult = true
			refused, refusalErr := captureRefused(refusals, origin, source)
			if refusalErr != nil {
				return nil, false, refusalErr
			}
			if refused {
				continue
			}
			var resultID seam.OpaqueID
			var retained seam.ChildResultObservation
			st.mu.Lock()
			for id, obs := range st.results {
				if obs.ChildWorkOriginID != origin || obs.Source.Kind != source.Kind || obs.Source.ReceiptID != source.ReceiptID {
					continue
				}
				if !reflect.DeepEqual(obs.Source, source) || resultID != "" {
					st.mu.Unlock()
					return nil, false, fmt.Errorf("the retained child result identity is ambiguous")
				}
				resultID = id
				retained = obs
			}
			st.mu.Unlock()
			if resultID == "" {
				return &ChildRestartCase{Admission: rec.Admission, Delivery: rec.Delivery, Case: RestartResult, Source: &source, ContinueOrigin: true}, true, nil
			}
			if err := s.checkCapturedResultSettlement(retained); err != nil {
				return nil, false, err
			}
			if rec.Delivery == nil {
				continue
			}
			observed, readErr := s.ClassifyRestartCandidate(ctx, ChildRestartCandidate{Origin: origin, ResultID: resultID})
			if readErr != nil {
				return nil, false, readErr
			}
			if observed.Case == RestartDelivered || observed.Case == RestartNoDelivery {
				continue
			}
			observed.ContinueOrigin = true
			return &observed, true, nil
		}
		if !page.HasMore {
			return nil, hadResult, nil
		}
		if len(page.Sources) == 0 {
			return nil, false, fmt.Errorf("retained result pagination did not advance")
		}
		after = page.Sources[len(page.Sources)-1].Source.Key
	}
}
