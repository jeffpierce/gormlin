package contextwindow

import "github.com/jeffpierce/gormlin/internal/seam"

// InputOnlyWindowEvidence retains the source request's detached evidence
// without implying that its window applies to a pool with no admissible member.
func InputOnlyWindowEvidence(view *seam.UsageAttemptView) *seam.ContextWindowEvidence {
	if view == nil {
		return nil
	}
	return requestWindowFacts(view.LastObservation).typed
}

func qualifiedRequestWindow(o *seam.UsageObservation) *seam.ContextWindowEvidence {
	if o.ContextWindow == nil {
		return nil
	}
	out := *o.ContextWindow
	out.PlannedTokens, out.ObservedTokens, out.ObservedAt = nil, nil, nil
	if n := o.ContextWindow.PlannedTokens; n != nil && *n > 0 {
		value := *n
		out.PlannedTokens = &value
	}
	if !knownWindowDecision(out.DecisionSource) || (out.PlannedTokens != nil && out.DecisionSource == seam.ContextWindowDecisionNone) {
		out.DecisionSource = seam.ContextWindowDecisionLegacyUnconfirmed
	}
	if !knownWindowReason(out.ObservationReason) {
		out.ObservationReason = seam.ContextWindowEvidenceLegacyUnconfirmed
	}
	in := o.ContextWindow
	if in.ObservedTokens != nil && *in.ObservedTokens > 0 && in.ObservedAt != nil && !in.ObservedAt.IsZero() &&
		!o.ObservedAt.IsZero() && !in.ObservedAt.After(o.ObservedAt) &&
		in.ObservationSource == seam.ContextWindowObservationOllamaRunner && o.Source == "ollama.chat.usage" &&
		in.ObservationReason == seam.ContextWindowEvidenceNone {
		n, stamp := *in.ObservedTokens, *in.ObservedAt
		out.ObservedTokens, out.ObservedAt = &n, &stamp
		out.ObservationReason = seam.ContextWindowEvidenceNone
	} else {
		out.ObservationSource = seam.ContextWindowObservationNone
		if in.ObservedTokens != nil || out.DecisionSource == seam.ContextWindowDecisionLegacyUnconfirmed {
			out.ObservationReason = seam.ContextWindowEvidenceLegacyUnconfirmed
		} else if out.ObservationReason == seam.ContextWindowEvidenceNone {
			out.ObservationReason = seam.ContextWindowEvidenceRunnerNotReported
		}
	}
	return &out
}

func knownWindowDecision(source seam.ContextWindowDecisionSource) bool {
	switch source {
	case seam.ContextWindowDecisionNone, seam.ContextWindowDecisionOperatorConfigured,
		seam.ContextWindowDecisionMemoryCapped, seam.ContextWindowDecisionMemoryBelowMinimum,
		seam.ContextWindowDecisionTrained, seam.ContextWindowDecisionTrainedCapUnreported,
		seam.ContextWindowDecisionTrainedOperatorCeiling, seam.ContextWindowDecisionOllamaDefault,
		seam.ContextWindowDecisionTrainedUnavailable, seam.ContextWindowDecisionRemote, seam.ContextWindowDecisionLegacyUnconfirmed:
		return true
	}
	return false
}

func knownWindowReason(reason seam.ContextWindowEvidenceReason) bool {
	switch reason {
	case seam.ContextWindowEvidenceNone, seam.ContextWindowEvidenceLoadFailed, seam.ContextWindowEvidenceRunnerReadFailed,
		seam.ContextWindowEvidenceRunnerNotReported, seam.ContextWindowEvidenceRemote, seam.ContextWindowEvidenceLegacyUnconfirmed:
		return true
	}
	return false
}

// A newer attempt can report a window before it supplies an input count.
// Keep the previous numerator, but do not discard that newer denominator.
func retainLatestRequestWindow(m, latest seam.ContextWindowMeasurement, a seam.UsageAttribution) seam.ContextWindowMeasurement {
	if latest.WindowEvidence == nil || latest.WindowTokens == nil {
		return m
	}
	m.WindowEvidence, m.WindowAttemptID, m.WindowObservedAt = latest.WindowEvidence, latest.WindowAttemptID, latest.WindowObservedAt
	m.WindowTokens, m.WindowSource, m.WindowSourceReason = latest.WindowTokens, latest.WindowSource, latest.WindowSourceReason
	m.WindowSourceVendor, m.WindowSourceDerived = latest.WindowSourceVendor, latest.WindowSourceDerived
	m.WindowModelLimitTokens, m.WindowPriceTierTokens = latest.WindowModelLimitTokens, latest.WindowPriceTierTokens
	m.WindowCapped, m.WindowLongContextOptIn = latest.WindowCapped, latest.WindowLongContextOptIn
	m.ObservationID = latest.ObservationID
	m.ConfiguredWindowTokens = a.ContextWindowTokens
	usable, reserve := attemptBudget(a, *m.WindowTokens)
	m.UsableTokens, m.ReserveTokens = usable, &reserve
	return m
}
