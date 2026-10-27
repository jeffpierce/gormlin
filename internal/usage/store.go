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

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type Store struct {
	usageLog *usagelog.Log
	log      *slog.Logger
	// opMu serializes every mutation, as the ledger's single writer did.
	opMu             sync.Mutex
	attempts         *book
	requirePolicy    bool
	dispatchGuard    func(context.Context, *ledger.WriteTx, seam.OpaqueID) error
	attemptObserver  seam.UsageAttemptChangeObserver
	timeActivity     seam.UsageAttemptActivity
	policyParkWriter func(context.Context, *ledger.WriteTx, seam.UsageAttemptView, seam.PolicyParkPreparation) error
	policyAdmission  *PolicyAdmissionAuthority
	policyConfig     func(context.Context, uint64) (config.Snapshot, error)
	moneyValuator    func(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)
}

// SetDispatchGuard installs the conversation owner's recovery fence before the
// store is shared. The check composes inside the same write as admission/effect.
func (s *Store) SetDispatchGuard(guard func(context.Context, *ledger.WriteTx, seam.OpaqueID) error) {
	s.dispatchGuard = guard
}

// RequirePolicy enables opted-in limit checks. Isolated callers stay
// explicitly ungoverned until the host opts in.
func (s *Store) RequirePolicy() { s.requirePolicy = true }

// NewStore loads the usage log into memory. A missing or unreadable file is
// logged with its cause and skipped; the store always starts. The ledger
// parameter is kept only to reach the data root's homes (wave C removes it).
func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	usageLog := l.Homes().Usage
	s := &Store{usageLog: usageLog, log: log, attempts: newBook()}
	lines := s.attempts.replay(usageLog)
	log.Info("usage: log loaded", "module", "usage", "path", "usage", "requests", lines)
	return s
}

// beginTx returns the transaction handed to the conversation owner's
// callbacks. Usage keeps no transaction of its own: it is always nil.
func (s *Store) beginTx(_ context.Context) (*ledger.WriteTx, error) { return nil, nil }

func rollback(_ *ledger.WriteTx) {}

func commit(_ *ledger.WriteTx) error { return nil }

func (s *Store) BeginAttempt(ctx context.Context, a seam.UsageAttribution) error {
	return s.beginAttempt(ctx, a, nil)
}

func (s *Store) beginAttempt(ctx context.Context, a seam.UsageAttribution, preparation *seam.PolicyParkPreparation) error {
	if a.AttemptID == "" || a.OperationID == "" || a.SelectedBinding.AccountID == "" || a.AdmittedAt.IsZero() {
		return errors.New("usage attribution identity incomplete")
	}
	if !a.Historical && (a.Metadata.VendorID == "" || a.Metadata.BillingLaneID == "" || a.Metadata.IntendedClass == "") {
		return errors.New("usage requires exact accepted vendor and billing intent")
	}
	moneyObservation, err := s.preflightMoneyAdmission(ctx, a, preparation)
	if err != nil {
		return err
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	tx, err := s.beginTx(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, tx, a.OperationID); err != nil {
			return err
		}
	}
	if exists, err := s.existingAttempt(ctx, tx, a, preparation); exists {
		return err
	}
	authorization, err := s.preparePolicyAdmission(ctx, tx, a, preparation)
	if err != nil {
		return err
	}
	decision, requestHeld, reason, policyErr := s.policyDecisionWithAuthorization(ctx, tx, a, authorization)
	timeDecision, timeHeld, timeErr := s.timePolicyDecisionWithAuthorization(ctx, tx, a, authorization)
	if timeErr != nil && !timeHeld {
		return timeErr
	}
	moneyDecision, moneyHeld, moneyErr := s.moneyPolicyDecision(ctx, tx, a, authorization, moneyObservation)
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
	}
	scope := policyScope(a)
	var requestLimit any
	if decision.Rule != nil {
		requestLimit = decision.Rule.RequestLimit
	}
	s.log.Info("usage: request policy admission", "module", "usage", "operation_id", a.OperationID,
		"attempt_id", a.AttemptID, "config_revision", a.ConfigRevision, "policy_id", decision.PolicyID,
		"policy_outcome", decision.Outcome, "decision_reason", countReason, "request_held", requestHeld, "admission_held", held,
		"admission_reason", admissionReason,
		"policy_cause_type", policyCauseType(policyErr),
		"occupied_before", decision.OccupiedBefore, "request_limit", requestLimit,
		"account_id", scope.AccountID, "route_instance_id", scope.RouteInstanceID,
		"vendor_model_id", scope.VendorModelID, "execution_mode", scope.ExecutionMode,
		"model_binding_id", scope.ModelBindingID, "billing_lane_id", scope.BillingLaneID)
	v := seam.UsageAttemptView{Attribution: a, Outcome: "admitted", Coverage: "unknown", Reason: "no_provider_usage_observed", UsageEvidenceClass: "unknown", ProviderSession: a.ProviderSession, PolicyDecision: &decision, TimePolicyDecision: timeDecision}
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
	if preparation != nil && s.policyAdmission != nil {
		if err := s.policyAdmission.Finalize(ctx, tx, v, *preparation); err != nil {
			return err
		}
	} else if held && preparation != nil {
		if err := s.retainPolicyPark(ctx, tx, v, *preparation); err != nil {
			return err
		}
	}
	if err := commit(tx); err != nil {
		return err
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
