package conversation

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childSourceRestart is the outcome source of a child that was unfinished when
// Gormlin stopped. Its durable fact is the child's assignment job, which boot
// has already marked interrupted with the cause.
const childSourceRestart = "restart_interrupted"

// Restart dispositions of one child (or one of its captured results).
const (
	RestartDelivered  = "delivered"   // the parent's transcript, the recorded publication or the quiet record already holds the result
	RestartRepublish  = "republish"   // result captured, not in the parent's transcript
	RestartInterrupt  = "interrupt"   // no captured result: capture an interrupted outcome and deliver it
	RestartNoDelivery = "no_delivery" // nothing reaches the parent by design (ended without a result, or a local abandon)
	RestartUnreadable = "unreadable"  // the parent's transcript could not be read; Err says why

	restartSourceRefPrefix = "child result "
)

// ChildRestartCase is what boot found for one child assignment job.
type ChildRestartCase struct {
	Admission seam.ChildAdmission
	Delivery  *seam.WorkExecutionEnroll
	JobState  string
	Case      string
	ResultID  seam.OpaqueID
	Err       error
}

// ClassifyChildrenAtRestart reads every child assignment job and says which of
// its results the parent already holds. It changes nothing.
func (s *Store) ClassifyChildrenAtRestart(ctx context.Context) ([]ChildRestartCase, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	origins := sortedChildOrigins(st)
	results := map[seam.OpaqueID][]seam.ChildResultObservation{}
	for _, obs := range st.results {
		results[obs.ChildWorkOriginID] = append(results[obs.ChildWorkOriginID], obs)
	}
	published := map[seam.OpaqueID]bool{}
	for id := range st.published {
		published[id] = true
	}
	// A result recorded without a wake already has its disposition; boot does
	// not turn it into the wake the rule withheld.
	for id := range st.quiet {
		published[id] = true
	}
	st.mu.Unlock()
	var out []ChildRestartCase
	for _, rec := range origins {
		adm := rec.Admission
		job, err := s.homes.Jobs.Read(string(adm.WorkOriginID))
		if err != nil {
			return nil, fmt.Errorf("conversation: reading child assignment job %s: %w", adm.WorkOriginID, err)
		}
		base := ChildRestartCase{Admission: adm, Delivery: rec.Delivery, JobState: job.State}
		own := results[adm.WorkOriginID]
		sort.Slice(own, func(a, b int) bool { return own[a].ResultSequence < own[b].ResultSequence })
		if len(own) == 0 {
			base.Case = RestartNoDelivery
			if job.State == jobfiles.StateInterrupted {
				base.Case = RestartInterrupt
			}
			out = append(out, base)
			continue
		}
		for _, obs := range own {
			c := base
			c.ResultID = obs.ResultID
			switch {
			case obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon:
				c.Case = RestartNoDelivery
			case published[obs.ResultID]:
				c.Case = RestartDelivered
			default:
				c.Case, c.Err = s.parentHoldsChildResult(ctx, adm, obs.ResultID)
			}
			out = append(out, c)
		}
	}
	return out, nil
}

// ChildResultSettled reports whether a captured child result already has its disposition for the parent: it
// was published, or recorded quietly without a wake. Such a result needs no delivery and no parent read.
func (s *Store) ChildResultSettled(id seam.OpaqueID) bool {
	st, err := s.children()
	if err != nil {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.published[id]; ok {
		return true
	}
	_, quiet := st.quiet[id]
	return quiet
}

// ChildOriginWaiting counts what a child origin still has to deliver to its parent: captured results that are
// not published or quiet, plus one while its job is still running or held. Zero means nothing is waiting, so a
// parent that cannot be read costs the origin nothing.
func (s *Store) ChildOriginWaiting(origin seam.OpaqueID) int {
	st, err := s.children()
	if err != nil {
		return 1
	}
	waiting := 0
	st.mu.Lock()
	for _, obs := range st.results {
		if obs.ChildWorkOriginID != origin || obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
			continue
		}
		if _, ok := st.published[obs.ResultID]; ok {
			continue
		}
		if _, ok := st.quiet[obs.ResultID]; ok {
			continue
		}
		waiting++
	}
	st.mu.Unlock()
	if job, readErr := s.homes.Jobs.Read(string(origin)); readErr != nil || job.State == jobfiles.StateRunning || job.State == jobfiles.StateHeld {
		waiting++
	}
	return waiting
}

// parentHoldsChildResult reads the parent's transcript for the committed inbox
// item the result's publication would have carried.
func (s *Store) parentHoldsChildResult(ctx context.Context, adm seam.ChildAdmission, result seam.OpaqueID) (string, error) {
	held, err := s.HoldsInboxSource(ctx, adm.Producer.ConversationID, restartSourceRefPrefix+string(result))
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
		return RestartNoDelivery, nil
	}
	if err != nil {
		return RestartUnreadable, err
	}
	if held {
		return RestartDelivered, nil
	}
	return RestartRepublish, nil
}

// OpenRestartedMessageProducer rebuilds the producer of a Prime turn that ended
// with an earlier run, from the identity its child admission kept. The turn's
// in-process operation is gone; the admission is the durable record.
func (s *Store) OpenRestartedMessageProducer(lifetime context.Context, identity seam.WorkProducerIdentity) (*WorkProducer, error) {
	if identity.Kind != MessageWorkProducerKind {
		return nil, producerUnavailable("restart_producer_kind")
	}
	return s.NewWorkProducer(lifetime, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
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
