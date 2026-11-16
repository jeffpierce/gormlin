package conversation

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildRestartCandidate names existing job evidence, never executable work.
type ChildRestartCandidate struct {
	Origin    seam.OpaqueID
	ResultID  seam.OpaqueID
	authority *restartChildAuthority
}

// RestartChildCandidates excludes every admission made by this process, even
// when the executor's first successful scan happens long after startup, and
// every child whose own records settle it (ScanRestartChildren).
func (s *Store) RestartChildCandidates() ([]ChildRestartCandidate, error) {
	scan, err := s.ScanRestartChildren(context.Background())
	return scan.Candidates, err
}

func (s *Store) childRestartCandidates(bootOnly bool) ([]ChildRestartCandidate, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	byOrigin := make(map[seam.OpaqueID][]seam.OpaqueID)
	for id, result := range st.results {
		byOrigin[result.ChildWorkOriginID] = append(byOrigin[result.ChildWorkOriginID], id)
	}
	var out []ChildRestartCandidate
	for origin, record := range st.origins {
		if _, boot := st.bootOrigins[origin]; bootOnly && !boot {
			continue
		}
		ids := byOrigin[origin]
		if len(ids) == 0 {
			ids = []seam.OpaqueID{""}
		} else if bootOnly {
			// A result may enter its pending owner just after this snapshot.
			// Keep an origin-level candidate alongside captured-result entries so
			// later exact recovery is not omitted from the boot backlog.
			ids = append(ids, "")
		}
		for _, id := range ids {
			candidate := ChildRestartCandidate{Origin: origin, ResultID: id}
			if bootOnly {
				candidate.authority = &restartChildAuthority{store: s, admission: record.Admission}
			}
			out = append(out, candidate)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Origin != out[j].Origin {
			return out[i].Origin < out[j].Origin
		}
		left, right := st.results[out[i].ResultID], st.results[out[j].ResultID]
		if left.ResultSequence != right.ResultSequence {
			return left.ResultSequence < right.ResultSequence
		}
		return out[i].ResultID < out[j].ResultID
	})
	return out, nil
}

// classifyRestartCandidate rereads current evidence on every retry. A missing
// parent/job is an observable wait, not successful delivery or permission to run.
func (s *Store) classifyRestartCandidate(ctx context.Context, candidate ChildRestartCandidate) (ChildRestartCase, error) {
	if err := ctx.Err(); err != nil {
		return ChildRestartCase{}, err
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return ChildRestartCase{}, err
	}
	if err = checkPendingChildCaptureOrigin(root, candidate.Origin); err != nil {
		return ChildRestartCase{}, err
	}
	st, err := s.children()
	if err != nil {
		return ChildRestartCase{}, err
	}
	st.mu.Lock()
	rec, found := st.origins[candidate.Origin]
	result, captured := st.results[candidate.ResultID]
	if candidate.ResultID == "" {
		// An interrupted capture may have succeeded before publication failed.
		for _, obs := range st.results {
			if obs.ChildWorkOriginID == candidate.Origin && obs.Source.Kind == childSourceRestart {
				result, captured = obs, true
				break
			}
		}
	}
	progress, progressing := st.progress[result.ResultID]
	publication, published := st.published[result.ResultID]
	quiet, quietFound := st.quiet[result.ResultID]
	st.mu.Unlock()
	if err = checkPendingChildCaptureOrigin(root, candidate.Origin); err != nil {
		return ChildRestartCase{}, err
	}
	if !found {
		return ChildRestartCase{}, fmt.Errorf("child restart origin %s is unavailable", candidate.Origin)
	}
	c := ChildRestartCase{Admission: rec.Admission, Delivery: rec.Delivery, ResultID: result.ResultID, candidate: candidate}
	job, err := s.homes.Jobs.Read(string(candidate.Origin))
	if err != nil {
		return c, fmt.Errorf("reading child assignment job %s: %w", candidate.Origin, err)
	}
	c.JobState = job.State
	if candidate.ResultID == "" {
		next, hadDecision, finishedAdmission, unfinishedAdmission, scanErr := s.nextRestartDecision(ctx, rec, st)
		if scanErr != nil {
			return c, fmt.Errorf("read retained child work outcomes: %w", scanErr)
		}
		if next != nil {
			next.JobState = job.State
			next.candidate = candidate
			return *next, nil
		}
		if finishedAdmission {
			resultCase, hadResult, resultErr := s.nextRestartResult(ctx, rec, st)
			if resultErr != nil {
				return c, fmt.Errorf("read retained child provider results: %w", resultErr)
			}
			if resultCase != nil {
				resultCase.JobState = job.State
				resultCase.candidate = candidate
				return *resultCase, nil
			}
			if hadResult && !unfinishedAdmission && !captured {
				c.Case = RestartNoDelivery
				return c, nil
			}
		}
		if !captured && (finishedAdmission || unfinishedAdmission) {
			return c, fmt.Errorf("a retained child admission needs exact lineage and result recovery")
		}
		if !captured && hadDecision && !unfinishedAdmission {
			c.Case = RestartNoDelivery
			return c, nil
		}
	}
	if !captured {
		if candidate.ResultID != "" {
			return c, fmt.Errorf("child restart result %s is unavailable", candidate.ResultID)
		}
		c.Case = RestartNoDelivery
		if job.State == jobfiles.StateInterrupted {
			c.Case = RestartInterrupt
		}
		return c, nil
	}
	if result.ChildWorkOriginID != candidate.Origin {
		return c, fmt.Errorf("child restart result belongs to another origin")
	}
	if err := s.checkCapturedResultSettlement(result); err != nil {
		return c, fmt.Errorf("child restart result settlement is unresolved: %w", err)
	}
	switch {
	case result.Source.Kind == childSourceNativeAbandon || result.Source.Kind == childSourceOrdinaryAbandon:
		c.Case = RestartNoDelivery
	case progressing && progress.Phase == "review" && !progress.HookPending:
		c.Case = RestartNoDelivery // review copy and accounting already settled; never wake
	case progressing && progress.Phase == "settled" && !progress.HookPending:
		// Settled is written only after the parent's wake was admitted and its
		// accounting ran, so an earlier process's settled publication is delivered.
		c.Case = RestartDelivered
	case progressing && progress.Phase != "prepared" && progress.restarted:
		c.Case = RestartReview // canonical publication reconciles evidence/accounting only
	case progressing && (progress.Phase != "settled" || progress.HookPending):
		c.Case = RestartRepublish // retry the same process-local publication, not a new wake
	case published && !progressing:
		confirmed, proofErr := s.legacyChildPublicationDelivered(ctx, result, publication)
		if proofErr != nil {
			c.Case, c.Err = RestartUnreadable, proofErr
		} else if confirmed {
			c.Case = RestartDelivered
		} else {
			c.Case = RestartReview
		}
	case quietFound && !quiet.HookPending:
		c.Case = RestartDelivered
	case quietFound:
		c.Case = RestartRepublish // quiet owner accounting still owed
	default:
		c.Case, c.Err = s.parentHoldsChildResult(ctx, rec.Admission, result.ResultID)
	}
	return c, nil
}
