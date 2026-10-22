package usage

import "github.com/jeffpierce/gormlin/internal/seam"

// AdmissionError links a committed attempt to its receipt and carries detached
// copies of the exact policy evidence retained with that attempt.
type AdmissionError struct {
	Cause           error
	retained        bool
	requestDecision *seam.RequestPolicyDecision
	timeDecision    *seam.TimePolicyDecision
}

func (e *AdmissionError) Error() string         { return e.Cause.Error() }
func (e *AdmissionError) Unwrap() error         { return e.Cause }
func (e *AdmissionError) AttemptRetained() bool { return e.retained }

// PolicyDecisions returns detached decision data so consumers cannot mutate
// the evidence retained in the usage attempt projection.
func (e *AdmissionError) PolicyDecisions() (seam.RequestPolicyDecision, *seam.TimePolicyDecision) {
	var request seam.RequestPolicyDecision
	if e.requestDecision != nil {
		request = *e.requestDecision
		if e.requestDecision.Rule != nil {
			rule := *e.requestDecision.Rule
			request.Rule = &rule
		}
	}
	return request, cloneTimePolicyDecision(e.timeDecision)
}

func newAdmissionError(cause error, view *seam.UsageAttemptView, retained bool) *AdmissionError {
	e := &AdmissionError{Cause: cause, retained: retained}
	if view != nil {
		if view.PolicyDecision != nil {
			decision := *view.PolicyDecision
			if view.PolicyDecision.Rule != nil {
				rule := *view.PolicyDecision.Rule
				decision.Rule = &rule
			}
			e.requestDecision = &decision
		}
		e.timeDecision = cloneTimePolicyDecision(view.TimePolicyDecision)
	}
	return e
}

func cloneTimePolicyDecision(source *seam.TimePolicyDecision) *seam.TimePolicyDecision {
	if source == nil {
		return nil
	}
	decision := *source
	if source.Rule != nil {
		rule := *source.Rule
		decision.Rule = &rule
	}
	if source.Summary != nil {
		summary := *source.Summary
		summary.Gaps = append([]seam.TimePolicyGap(nil), source.Summary.Gaps...)
		for i := range summary.Gaps {
			summary.Gaps[i].SampleAttemptIDs = append([]seam.OpaqueID(nil), source.Summary.Gaps[i].SampleAttemptIDs...)
		}
		decision.Summary = &summary
	}
	return &decision
}
