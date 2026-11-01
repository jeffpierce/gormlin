package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Observe(ctx context.Context, id seam.OpaqueID, o seam.UsageObservation) error {
	return s.observe(ctx, id, o, false)
}

func (s *Store) observe(ctx context.Context, id seam.OpaqueID, o seam.UsageObservation, late bool) error {
	if err := s.observeLocked(id, o, late); err != nil {
		return err
	}
	s.notifyAttemptChange(ctx, id)
	return nil
}

func (s *Store) observeLocked(id seam.OpaqueID, o seam.UsageObservation, late bool) error {
	if o.Source == "" || (o.Scope != "request_cumulative" && o.Scope != "thread_cumulative") {
		return errors.New("usage source/scope invalid")
	}
	if err := validateCounters(o.Counters); err != nil {
		return err
	}
	if o.Last != nil {
		if err := validateCounters(*o.Last); err != nil {
			return err
		}
	}
	raw, err := numericFacts(o.RawFacts)
	if err != nil {
		return err
	}
	o.RawFacts = raw
	if o.ObservedAt.IsZero() {
		o.ObservedAt = time.Now().UTC()
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	st, err := s.load(id)
	if err != nil {
		return err
	}
	v := st.view
	if v.EffectAt == nil {
		return errors.New("usage observation before effect reservation")
	}
	if late {
		if err := validateLateObservation(v, o); err != nil {
			return err
		}
	}
	if v.FinishedAt != nil {
		if late {
			return s.retainLate(st, o)
		}
		return errors.New("usage observation after finalized attempt")
	}
	if o.ProviderSession != nil && v.ProviderSession != nil && (o.ProviderSession.ProviderSessionID != v.ProviderSession.ProviderSessionID || (v.ProviderSession.ProviderTurnID != "" && o.ProviderSession.ProviderTurnID != "" && o.ProviderSession.ProviderTurnID != v.ProviderSession.ProviderTurnID)) {
		return errors.New("usage provider session mismatch")
	}
	event := seam.NewOpaqueID()
	v.Coverage = "partial"
	v.Reason = o.Reason
	if o.Scope == "thread_cumulative" {
		var before seam.UsageCounters
		if st.cumulative != nil {
			before = *st.cumulative
		}
		cumulative := mergeCounters(before, o.Counters)
		reset := !monotonic(before, o.Counters)
		if st.baseline != nil {
			var ok bool
			v.Counters, ok = subtract(cumulative, *st.baseline)
			reset = reset || !ok
		} else {
			v.Counters = seam.UsageCounters{}
			v.Reason = "native_baseline_unavailable"
		}
		if reset {
			v.Counters = seam.UsageCounters{}
			v.Reason = "native_counter_reset"
			st.baseline = nil
		}
		st.cumulative = &cumulative
	} else {
		v.Counters = mergeCounters(v.Counters, o.Counters)
	}
	if !hasCounters(v.Counters) && !hasCounters(o.Counters) && (o.Last == nil || !hasCounters(*o.Last)) {
		v.Coverage = "pending" // attempt still in flight; this observation carried no counters
	}
	v.EvidenceCount++
	if v.FirstEvidenceID == "" {
		v.FirstEvidenceID = event
	}
	v.LatestEvidenceID = event
	v.LastSource = o.Source
	v.LastObservedAt = &o.ObservedAt
	v.LastObservationID = event
	v.UsageEvidenceClass = o.EvidenceClass
	v.LastObservation = &o
	if o.ProviderSession != nil {
		v.ProviderSession = o.ProviderSession
	}
	if o.ProviderRequestID != "" {
		v.ProviderRequestID = o.ProviderRequestID
	}
	st.view = v
	s.attempts.put(st)
	s.log.Info("usage: evidence retained", "module", "usage", "operation_id", v.Attribution.OperationID, "attempt_id", id, "event_id", event, "source", o.Source, "scope", o.Scope, "coverage", v.Coverage, "service_tier_observed", o.ObservedServiceTier != "", "service_tier", o.ObservedServiceTier, "reason", v.Reason)
	return nil
}
