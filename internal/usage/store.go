// Package usage accounts for provider requests. Finished requests are lines of
// the usage log (usage/<YYYY-MM>.jsonl); everything else (running requests,
// admission holds, totals, ceilings, graphs) is computed in memory from that
// log and ends with the process.
package usage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type Store struct {
	usageLog *usagelog.Log
	log      *slog.Logger
	// opMu serializes every mutation, so there is one writer.
	opMu             sync.Mutex
	attempts         *book
	budget           *budgetTotals
	requirePolicy    bool
	dispatchGuard    func(context.Context, seam.OpaqueID) error
	attemptObserver  seam.UsageAttemptChangeObserver
	usageSink        atomic.Pointer[usageSinkBox]
	timeActivity     seam.UsageAttemptActivity
	policyParkWriter func(context.Context, seam.UsageAttemptView, seam.PolicyParkPreparation) error
	policyAdmission  *PolicyAdmissionAuthority
	policyConfig     func(context.Context, uint64) (config.Snapshot, error)
	moneyValuator    func(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)
	moneyQuoter      func(context.Context, seam.UsageAttemptView) (seam.PricingEstimate, string)
	// unpricedWarned: the models and lanes already warned as held without a
	// price (noteMoneyPrice). Guarded by opMu.
	unpricedWarned map[unpricedLane]bool
}

// SetDispatchGuard installs the conversation owner's recovery fence before the
// store is shared. The check composes inside the same write as admission/effect.
func (s *Store) SetDispatchGuard(guard func(context.Context, seam.OpaqueID) error) {
	s.dispatchGuard = guard
}

// RequirePolicy enables opted-in limit checks. Isolated callers stay
// explicitly ungoverned until the host opts in.
func (s *Store) RequirePolicy() { s.requirePolicy = true }

// NewStore loads the usage log into memory. A missing or unreadable file is
// logged with its cause and skipped; the store always starts. l
// supplies the data root's usage log.
func NewStore(l *homes.Homes, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	usageLog := l.Usage
	s := &Store{usageLog: usageLog, log: log, attempts: newBook()}
	replayStarted := time.Now()
	lines, coverage := s.attempts.replay(usageLog)
	seedStarted := time.Now()
	s.seedBudget(coverage)
	log.Info("usage: log loaded", "module", "usage", "path", "usage", "requests", lines,
		"replay_ms", seedStarted.Sub(replayStarted).Milliseconds(), "budget_seed_ms", time.Since(seedStarted).Milliseconds())
	return s
}

func (s *Store) BeginAttempt(ctx context.Context, a seam.UsageAttribution) error {
	return s.beginAttempt(ctx, a, nil)
}

func (s *Store) beginAttempt(ctx context.Context, a seam.UsageAttribution, preparation *seam.PolicyParkPreparation) error {
	a = cloneUsageData(a)
	preparation = cloneUsageData(preparation)
	if a.AttemptID == "" || a.OperationID == "" || a.SelectedBinding.AccountID == "" || a.AdmittedAt.IsZero() {
		return errors.New("usage attribution identity incomplete")
	}
	if a.Metadata.VendorID == "" || a.Metadata.BillingLaneID == "" || a.Metadata.IntendedClass == "" {
		return errors.New("usage requires exact accepted vendor and billing intent")
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		moneyObservation, err := s.preflightMoneyAdmission(ctx, a, preparation)
		if err != nil {
			return err
		}
		s.opMu.Lock()
		err = s.admitCapturedAttempt(ctx, a, preparation, moneyObservation)
		s.opMu.Unlock()
		if !errors.Is(err, errMoneyAdmissionChanged) {
			return err
		}
		// Relevant evidence, rules or authorization changed while pricing.
		// Recapture without holding the writer; no grant/slot was consumed.
	}
}

// admitCapturedAttempt runs under opMu. Prepare qualifies but does not consume
// consent; Finalize is reached only after money evidence requalification.
func (s *Store) admitCapturedAttempt(ctx context.Context, a seam.UsageAttribution, preparation *seam.PolicyParkPreparation, moneyObservation *moneyAdmissionObservation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, a.OperationID); err != nil {
			return err
		}
	}
	if exists, err := s.existingAttempt(ctx, a, preparation); exists {
		return err
	}
	authorization, err := s.preparePolicyAdmission(ctx, a, preparation)
	if err != nil {
		return err
	}
	continuing := s.attempts.operationAdmitted(a.OperationID)
	decision, requestHeld, reason, policyErr := s.policyDecisionWithAuthorization(ctx, a, authorization, continuing)
	timeDecision, timeHeld, timeErr := s.timePolicyDecisionWithAuthorization(ctx, a, authorization, continuing)
	if timeErr != nil && !timeHeld {
		return timeErr
	}
	moneyDecision, moneyHeld, moneyErr := s.moneyPolicyDecision(ctx, a, authorization, moneyObservation, continuing)
	if moneyErr != nil && !moneyHeld {
		return moneyErr
	}
	held := requestHeld || timeHeld || moneyHeld
	countReason := reason
	admissionReason := countReason
	if timeHeld {
		admissionReason = "elapsed_time_limit_reached"
	}
	if moneyHeld {
		admissionReason = "estimated_money_limit_reached"
		if moneyReason(moneyDecision) == reasonModelPriceUnavailable {
			admissionReason = reasonModelPriceUnavailable
		}
	}
	scope := policyScope(a)
	var requestLimit, period, periodStart any
	if decision.Rule != nil {
		requestLimit = decision.Rule.RequestLimit
		period, periodStart = decision.Rule.Period, decision.Rule.PeriodQuery(a.AdmittedAt).WindowStart
	}
	s.log.Info("usage: request policy admission", "module", "usage", "operation_id", a.OperationID,
		"attempt_id", a.AttemptID, "config_revision", a.ConfigRevision, "policy_id", decision.PolicyID,
		"policy_outcome", decision.Outcome, "decision_reason", countReason, "request_held", requestHeld, "admission_held", held,
		"admission_reason", admissionReason, "operation_in_flight", continuing,
		"in_flight_rule", admissionCeilingRule(continuing, requestHeld, timeHeld, moneyHeld, countReason, timeReason(timeDecision), moneyReason(moneyDecision)),
		"policy_cause_type", policyCauseType(policyErr),
		"occupied_before", decision.OccupiedBefore, "request_limit", requestLimit, "period", period, "period_start", periodStart,
		"account_id", scope.AccountID, "route_instance_id", scope.RouteInstanceID,
		"vendor_model_id", scope.VendorModelID, "execution_mode", scope.ExecutionMode,
		"model_binding_id", scope.ModelBindingID, "billing_lane_id", scope.BillingLaneID)
	v := seam.UsageAttemptView{Attribution: a, Outcome: "admitted", Coverage: "pending", Reason: "no_provider_usage_observed", UsageEvidenceClass: "pending", ProviderSession: a.ProviderSession, PolicyDecision: &decision, TimePolicyDecision: timeDecision}
	v.PolicyAuthorization = authorization
	v.MoneyPolicyDecision = moneyDecision
	if held {
		finished := a.AdmittedAt
		v.FinishedAt = &finished
		v.NoEffectQualified = true
		v.Outcome = "held"
		v.Reason = admissionReason
	}
	st := attemptState{view: v, reserved: !held && (decision.Outcome == policyAllowed || decision.Outcome == policyUnavailable)}
	if err := ctx.Err(); err != nil {
		return err
	}
	if preparation != nil && s.policyAdmission != nil {
		if err := s.finalizePolicyAdmission(ctx, v, *preparation); err != nil {
			return err
		}
	} else if held && preparation != nil {
		if err := s.retainPolicyPark(ctx, v, *preparation); err != nil {
			return err
		}
	}
	s.attempts.put(st)
	if held && preparation != nil {
		s.logPolicyPark(v, *preparation)
	}
	if held {
		timeOutcome := "not_evaluated"
		if timeDecision != nil {
			timeOutcome = timeDecision.Outcome
		}
		moneyOutcome := "not_evaluated"
		if moneyDecision != nil {
			moneyOutcome = moneyDecision.Outcome
		}
		s.log.Info("usage: admission hold retained", "module", "usage", "receipt", true, "operation_id", a.OperationID, "trace_id", a.TraceID, "config_revision", a.ConfigRevision, "attempt_id", a.AttemptID, "admission_reason", admissionReason, "request_policy_outcome", decision.Outcome, "time_policy_outcome", timeOutcome, "money_policy_outcome", moneyOutcome, "provider_dispatch_attempted", false, "paid_effect_proven", false)
	} else {
		s.warnPolicyUnavailableContinued(a, decision, countReason, policyErr, timeDecision, moneyDecision)
		s.log.Info("usage: dispatch intent held in process", "module", "usage", "receipt", true, "operation_id", a.OperationID, "trace_id", a.TraceID, "config_revision", a.ConfigRevision, "attempt_id", a.AttemptID, "account_id", a.SelectedBinding.AccountID, "route_instance_id", a.SelectedBinding.RouteInstanceID, "billing_lane_id", a.Metadata.BillingLaneID, "dispatch_ordinal", a.DispatchOrdinal, "paid_effect_proven", false)
	}
	if held {
		holdErr := policyErr
		if timeHeld {
			holdErr = timeErr
		}
		if moneyHeld {
			holdErr = moneyErr
		}
		if holdErr != nil {
			return newAdmissionError(holdErr, &v, true)
		}
	}
	return nil
}

// load returns the attempt or an error naming it.
func (s *Store) load(id seam.OpaqueID) (attemptState, error) {
	st, ok := s.attempts.get(id)
	if !ok {
		return attemptState{}, fmt.Errorf("usage attempt %s is not known to this process", id)
	}
	return st, nil
}

var _ seam.UsageWriter = (*Store)(nil)
var _ seam.UsageReader = (*Store)(nil)
