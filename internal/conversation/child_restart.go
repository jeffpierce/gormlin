package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childSourceRestart is the outcome source of a child that was unfinished when
// Gormlin stopped. Its durable fact is the child's assignment job, which boot
// has already marked interrupted with the cause.
const childSourceRestart = "restart_interrupted"

// Restart dispositions of one child (or one of its captured results).
const (
	RestartDelivered  = "delivered"         // committed parent evidence, settled progress or quiet disposition holds the result
	RestartRepublish  = "republish"         // result captured, not in the parent's transcript
	RestartInterrupt  = "interrupt"         // no captured result: capture an interrupted outcome and deliver it
	RestartDecision   = "retained_decision" // capture the original durable refusal/hold first
	RestartResult     = "retained_result"   // capture the exact retained provider result
	RestartNoDelivery = "no_delivery"       // nothing reaches the parent by design (ended without a result, or a local abandon)
	RestartReview     = "review_delivery"   // a previous activation may have reached the parent; never replay
	RestartUnreadable = "unreadable"        // the parent's transcript could not be read; Err says why

	restartSourceRefPrefix = "child result "
)

// ChildRestartCase is what boot found for one child assignment job.
type ChildRestartCase struct {
	Admission      seam.ChildAdmission
	Delivery       *seam.WorkExecutionEnroll
	JobState       string
	Case           string
	ResultID       seam.OpaqueID
	Source         *seam.ChildResultSource
	ContinueOrigin bool
	Err            error
	Inspection     RestartInspection
	candidate      ChildRestartCandidate
}

// Candidate carries the host-minted restart authority, when one exists.
func (c ChildRestartCase) Candidate() ChildRestartCandidate { return c.candidate }

// ClassifyChildrenAtRestart reads every child assignment job and says which of
// its results the parent already holds. It changes nothing.
func (s *Store) ClassifyChildrenAtRestart(ctx context.Context) ([]ChildRestartCase, error) {
	candidates, err := s.childRestartCandidates(false)
	if err != nil {
		return nil, err
	}
	var out []ChildRestartCase
	for _, candidate := range candidates {
		c, err := s.ClassifyRestartCandidate(ctx, candidate)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// ChildResultSettled reports whether a result has a settled disposition. A
// legacy publication needs exact committed parent evidence before it qualifies.
func (s *Store) ChildResultSettled(id seam.OpaqueID) bool {
	st, err := s.children()
	if err != nil {
		return false
	}
	st.mu.Lock()
	if childPublicationSettled(st, id) {
		st.mu.Unlock()
		return true
	}
	quiet, exists := st.quiet[id]
	pub, published := st.published[id]
	_, progressing := st.progress[id]
	obs, captured := st.results[id]
	st.mu.Unlock()
	if exists && !quiet.HookPending {
		return true
	}
	if published && !progressing && captured {
		confirmed, err := s.legacyChildPublicationDelivered(context.Background(), obs, pub)
		return err == nil && confirmed
	}
	return false
}

// ChildOriginWaiting counts what a child origin still has to deliver to its parent: captured results that are
// not settled or quiet, plus one while its job is still running or held. Zero means nothing is waiting, so a
// parent that cannot be read costs the origin nothing.
func (s *Store) ChildOriginWaiting(origin seam.OpaqueID) int {
	st, err := s.children()
	if err != nil {
		return 1
	}
	waiting := 0
	type legacy struct {
		obs seam.ChildResultObservation
		pub seam.ChildResultPublication
	}
	var check []legacy
	st.mu.Lock()
	for _, obs := range st.results {
		if obs.ChildWorkOriginID != origin || obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
			continue
		}
		if childPublicationSettled(st, obs.ResultID) {
			continue
		}
		if quiet, ok := st.quiet[obs.ResultID]; ok && !quiet.HookPending {
			continue
		}
		if pub, ok := st.published[obs.ResultID]; ok {
			if _, progressing := st.progress[obs.ResultID]; !progressing {
				check = append(check, legacy{obs, pub})
				continue
			}
		}
		waiting++
	}
	st.mu.Unlock()
	for _, c := range check {
		confirmed, err := s.legacyChildPublicationDelivered(context.Background(), c.obs, c.pub)
		if err != nil || !confirmed {
			waiting++
		}
	}
	if job, readErr := s.homes.Jobs.Read(string(origin)); readErr != nil || job.State == jobfiles.StateRunning || job.State == jobfiles.StateHeld {
		waiting++
	}
	return waiting
}

// parentHoldsChildResult reads the parent's transcript for the committed inbox
// item the result's publication would have carried.
func (s *Store) parentHoldsChildResult(ctx context.Context, adm seam.ChildAdmission, result seam.OpaqueID) (string, error) {
	held, err := s.HoldsInboxSource(ctx, adm.Producer.ConversationID, restartSourceRefPrefix+string(result))
	if err != nil {
		return RestartUnreadable, err
	}
	if held {
		return RestartDelivered, nil
	}
	return RestartRepublish, nil
}

// RestartSource is the outcome source of an interrupted child.
func RestartSource(adm seam.ChildAdmission) seam.ChildResultSource {
	return seam.ChildResultSource{Kind: childSourceRestart, OperationID: adm.OperationID, ReceiptID: adm.WorkOriginID}
}

func resolveRestartInterrupted(_ context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	job, err := producer.store.homes.Jobs.Read(string(out.ChildWorkOriginID))
	if err != nil {
		return fmt.Errorf("conversation: reading child assignment job %s: %w", out.ChildWorkOriginID, err)
	}
	if job.State != jobfiles.StateInterrupted {
		return admissionProtocol("child_restart_not_interrupted", "The child's assignment job is not interrupted, so there is no restart outcome to capture.")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeInterrupted, job.UpdatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "Gormlin stopped before this child finished and did not resume it. " + job.Cause + " Anything it did before the stop stays done; start it again as a new task if the work is still wanted.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.child_restart", Type: "gormlin_restarted_child_unfinished"}}
	return nil
}
