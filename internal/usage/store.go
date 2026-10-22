// Package usage owns durable accounting evidence over the operational ledger.
package usage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

type Store struct {
	ledger           *ledger.Ledger
	log              *slog.Logger
	requirePolicy    bool
	dispatchGuard    func(context.Context, *ledger.WriteTx, seam.OpaqueID) error
	attemptObserver  seam.UsageAttemptChangeObserver
	timeActivity     seam.UsageAttemptActivity
	policyParkWriter func(context.Context, *ledger.WriteTx, seam.UsageAttemptView, seam.PolicyParkPreparation) error
	policyAdmission  *PolicyAdmissionAuthority
	moneyValuator    func(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)
}

// SetDispatchGuard installs the conversation owner's recovery fence before the
// store is shared. The check composes inside the same write as admission/effect.
func (s *Store) SetDispatchGuard(guard func(context.Context, *ledger.WriteTx, seam.OpaqueID) error) {
	s.dispatchGuard = guard
}

// RequirePolicy enables durable policy observation and opted-in limit checks
// composition. Legacy isolated callers remain explicitly ungoverned until the
// host opts in, which keeps focused tests from silently claiming policy data.
func (s *Store) RequirePolicy() { s.requirePolicy = true }

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log}
}

func init() {
	ledger.Register(ledger.Migration{Version: 7, Name: "durable-usage-evidence", SQL: []string{
		`CREATE TABLE usage_revision (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL)`,
		`INSERT INTO usage_revision VALUES(1,0)`,
		`CREATE TABLE usage_attempts (
		 attempt_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL, conversation_id TEXT NOT NULL,
		 account_id TEXT NOT NULL, route_instance_id TEXT NOT NULL, model_binding_id TEXT NOT NULL,
		 billing_lane_id TEXT NOT NULL, admitted_ns INTEGER NOT NULL,
		 attribution_json TEXT NOT NULL, projection_json TEXT NOT NULL,
		 baseline_json TEXT, cumulative_json TEXT, source_receipt_id TEXT UNIQUE)`,
		`CREATE INDEX usage_window ON usage_attempts(admitted_ns,attempt_id)`,
		`CREATE INDEX usage_operation ON usage_attempts(operation_id)`,
		`CREATE TABLE usage_observations (
		 event_id TEXT PRIMARY KEY, attempt_id TEXT NOT NULL REFERENCES usage_attempts(attempt_id),
		 event_key TEXT NOT NULL, observed_ns INTEGER NOT NULL, observation_json TEXT NOT NULL,
		 UNIQUE(attempt_id,event_key))`,
	}})
}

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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, tx, a.OperationID); err != nil {
			return err
		}
	}
	if exists, err := existingAttempt(ctx, tx, a); exists {
		if preparation != nil {
			if replayErr := s.verifyPolicyParkReplay(ctx, tx, a, *preparation); replayErr != nil {
				return replayErr
			}
		}
		return err
	} else if err != nil {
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
	if err := insertAttempt(ctx, tx, v, ""); err != nil {
		return err
	}
	if err := insertPolicyDecision(ctx, tx, decision, policyScope(a), held); err != nil {
		return err
	}
	if preparation != nil && s.policyAdmission != nil {
		if err := s.policyAdmission.Finalize(ctx, tx, v, *preparation); err != nil {
			return err
		}
	} else if held && preparation != nil {
		if err := s.retainPolicyPark(ctx, tx, v, *preparation); err != nil {
			return err
		}
	}
	if err := bump(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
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
		s.log.Info("usage: dispatch intent durable", "module", "usage", "receipt", true, "operation_id", a.OperationID, "trace_id", a.TraceID, "config_revision", a.ConfigRevision, "attempt_id", a.AttemptID, "account_id", a.SelectedBinding.AccountID, "route_instance_id", a.SelectedBinding.RouteInstanceID, "billing_lane_id", a.Metadata.BillingLaneID, "dispatch_ordinal", a.DispatchOrdinal, "paid_effect_proven", false)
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

func insertAttempt(ctx context.Context, tx *ledger.WriteTx, v seam.UsageAttemptView, sourceReceipt string) error {
	a := v.Attribution
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	view, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var source any
	if sourceReceipt != "" {
		source = sourceReceipt
	}
	_, err = tx.Exec(ctx, `INSERT INTO usage_attempts(attempt_id,operation_id,conversation_id,account_id,route_instance_id,model_binding_id,billing_lane_id,admitted_ns,attribution_json,projection_json,source_receipt_id) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(a.AttemptID), string(a.OperationID), string(a.ConversationID), string(a.SelectedBinding.AccountID), string(a.SelectedBinding.RouteInstanceID), string(a.SelectedBinding.ModelBindingID), a.Metadata.BillingLaneID, a.AdmittedAt.UnixNano(), string(raw), string(view), source)
	return err
}

func loadView(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) (seam.UsageAttemptView, error) {
	var raw string
	err := tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(id)).Scan(&raw)
	var v seam.UsageAttemptView
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(raw), &v)
	return v, err
}
func saveView(ctx context.Context, tx *ledger.WriteTx, v seam.UsageAttemptView) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE usage_attempts SET projection_json=? WHERE attempt_id=?`, string(raw), string(v.Attribution.AttemptID))
	return err
}
func bump(ctx context.Context, tx *ledger.WriteTx) error {
	_, err := tx.Exec(ctx, `UPDATE usage_revision SET revision=revision+1 WHERE singleton=1`)
	return err
}

var _ seam.UsageWriter = (*Store)(nil)
var _ seam.UsageReader = (*Store)(nil)
