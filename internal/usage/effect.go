package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
	"time"
)

func (s *Store) MarkEffect(ctx context.Context, id seam.OpaqueID, e seam.UsageEffect) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := loadView(ctx, tx, id)
	if err != nil {
		return err
	}
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, tx, v.Attribution.OperationID); err != nil {
			return refusedBeforeEffect(v, err)
		}
	}
	if err := s.guardPolicyEffect(ctx, tx, v); err != nil {
		return refusedBeforeEffect(v, err)
	}
	if v.EffectAt != nil {
		return errors.New("usage attempt effect already reserved")
	}
	if v.FinishedAt != nil {
		return errors.New("usage attempt is already terminal")
	}
	if v.PolicyDecision != nil {
		unknownReservation := v.PolicyDecision.Outcome == policyUnavailable && v.Outcome == "admitted" && v.FinishedAt == nil && !v.NoEffectQualified
		if v.PolicyDecision.Outcome == policyHeld || (v.PolicyDecision.Outcome == policyUnavailable && !unknownReservation) || v.NoEffectQualified {
			return errors.New("usage attempt policy does not permit provider effect")
		}
		result, err := tx.Exec(ctx, `UPDATE usage_policy_decisions SET effect_marked=1 WHERE attempt_id=? AND effect_marked=0 AND released_at IS NULL AND (outcome NOT IN (?,?) OR (outcome=? AND reserved=1))`, string(id), policyHeld, policyUnavailable, policyUnavailable)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.New("usage attempt policy reservation is no longer active")
		}
	}
	if e.ObservedAt.IsZero() {
		e.ObservedAt = time.Now().UTC()
	}
	v.EffectAt = &e.ObservedAt
	v.Outcome = "effect_attempted"
	if e.ProviderSession != nil {
		v.ProviderSession = e.ProviderSession
	}
	if e.NativeContinuation != nil {
		if err := validateNativeContinuation(ctx, tx, v.Attribution, *e.NativeContinuation, e.ProviderSession); err != nil {
			return err
		}
		decision := *e.NativeContinuation
		v.NativeContinuation = &decision
	}
	baseline, err := nativeBaseline(ctx, tx, v)
	if err != nil {
		return err
	}
	if baseline != nil {
		raw, err := json.Marshal(baseline)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE usage_attempts SET baseline_json=? WHERE attempt_id=?`, string(raw), string(id)); err != nil {
			return err
		}
	}
	if err := saveView(ctx, tx, v); err != nil {
		return err
	}
	if err := bump(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: provider effect reserved", "module", "usage", "receipt", true, "operation_id", v.Attribution.OperationID, "trace_id", v.Attribution.TraceID, "attempt_id", id, "native_baseline_known", baseline != nil, "provider_completion_proven", false)
	return nil
}

func nativeBaseline(ctx context.Context, tx *ledger.WriteTx, v seam.UsageAttemptView) (*seam.UsageCounters, error) {
	a := v.Attribution
	mode, sourceReceipt := a.NativeContextMode, a.SourceReceiptID
	if v.NativeContinuation != nil {
		mode, sourceReceipt = v.NativeContinuation.Mode, v.NativeContinuation.SourceReceipt
	}
	if mode == "" {
		return nil, nil
	}
	if mode == seam.ContinuationEmpty || mode == seam.ContinuationImport {
		return zeroCounters(), nil
	}
	if sourceReceipt == "" || v.ProviderSession == nil {
		return nil, nil
	}
	var raw string
	err := tx.QueryRow(ctx, `SELECT receipt_json FROM receipts WHERE receipt_id=?`, string(sourceReceipt)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt seam.Receipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return nil, err
	}
	if receipt.ActualBinding == nil || !seam.SameNativeSelection(a.SelectedBinding, *receipt.ActualBinding) ||
		!seam.SameNativeRouteModelSelection(a.SelectedRouteModel, receipt.ActualRouteModel) || receipt.ProviderSession == nil ||
		receipt.ProviderSession.ProviderSessionID != v.ProviderSession.ProviderSessionID || receipt.Continuation == nil || receipt.Continuation.CredentialSource != a.CredentialSource {
		return nil, nil
	}
	op := receipt.OperationID
	if receipt.Recovery != nil {
		op = receipt.Recovery.SourceOperationID
	}
	rows, err := tx.Query(ctx, `SELECT projection_json,cumulative_json FROM usage_attempts WHERE operation_id=? AND cumulative_json IS NOT NULL ORDER BY admitted_ns DESC,attempt_id DESC`, string(op))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var viewRaw, totalRaw string
		if err := rows.Scan(&viewRaw, &totalRaw); err != nil {
			return nil, err
		}
		var prior seam.UsageAttemptView
		if err := json.Unmarshal([]byte(viewRaw), &prior); err != nil {
			return nil, err
		}
		if prior.Coverage != "complete" || prior.Outcome != "completed" || prior.FinishedAt == nil || prior.Attribution.Historical || prior.ProviderSession == nil || prior.ProviderSession.ProviderSessionID != v.ProviderSession.ProviderSessionID || prior.Attribution.CredentialSource != a.CredentialSource || !seam.SameNativeSelection(prior.Attribution.SelectedBinding, a.SelectedBinding) || !seam.SameNativeRouteModelSelection(prior.Attribution.SelectedRouteModel, a.SelectedRouteModel) {
			continue
		}
		var total seam.UsageCounters
		if err := json.Unmarshal([]byte(totalRaw), &total); err != nil {
			return nil, err
		}
		return &total, nil
	}
	return nil, rows.Err()
}

func (s *Store) FinishAttempt(ctx context.Context, id seam.OpaqueID, result seam.UsageAttemptResult) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := loadView(ctx, tx, id)
	if err != nil {
		return err
	}
	if v.FinishedAt != nil {
		if v.Outcome != result.Outcome || v.NoEffectQualified != result.NoEffectQualified {
			return errors.New("usage terminal result conflicts with retained outcome")
		}
		tx.Rollback()
		s.notifyAttemptChange(ctx, id)
		return nil
	}
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, tx, v.Attribution.OperationID); err != nil {
			return err
		}
	}
	if result.NoEffectQualified && v.EffectAt != nil {
		return errors.New("usage no-effect qualification conflicts with reserved effect")
	}
	if result.NoEffectQualified && v.EffectAt == nil {
		if err := releasePolicy(ctx, tx, id, v); err != nil {
			return err
		}
		v.NoEffectQualified = true
	}
	if result.FinishedAt.IsZero() {
		result.FinishedAt = time.Now().UTC()
	}
	v.FinishedAt = &result.FinishedAt
	v.Outcome = result.Outcome
	if result.Reason != "" {
		v.Reason = result.Reason
	}
	known := hasCounters(v.Counters) || (v.LastObservation != nil && (hasCounters(v.LastObservation.Counters) || (v.LastObservation.Last != nil && hasCounters(*v.LastObservation.Last))))
	finalCounts := v.LastObservation != nil && v.LastObservation.Complete && v.Counters.InputTokens != nil && v.Counters.OutputTokens != nil && v.Counters.TotalTokens != nil && v.Reason != "native_baseline_unavailable" && v.Reason != "native_counter_reset"
	providerFinal := false
	if !known {
		v.Coverage = "unknown"
		if v.EffectAt == nil {
			if v.NoEffectQualified {
				v.Reason = "adapter_preflight_no_effect"
			} else {
				v.Reason = "no_effect_unconfirmed"
			}
		}
	} else if result.Outcome == "completed" && finalCounts {
		v.Coverage = "complete"
		v.Reason = ""
	} else if finalCounts && result.Reason == "" && providerFinalObservation(v.LastObservation) {
		// The provider's own final count for a turn that failed or that
		// Gormlin rejected: the billed tokens are known, so cost and limits
		// are whole. The attempt keeps its outcome and named reason.
		v.Coverage, providerFinal = "complete", true
	} else {
		v.Coverage = "partial"
	}
	if err := saveView(ctx, tx, v); err != nil {
		return err
	}
	if err := bump(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: attempt finalized", "module", "usage", "receipt", true, "operation_id", v.Attribution.OperationID, "trace_id", v.Attribution.TraceID, "attempt_id", id, "outcome", v.Outcome, "coverage", v.Coverage, "reason", v.Reason, "provider_final_counts", providerFinal, "evidence_count", v.EvidenceCount)
	s.notifyAttemptChange(ctx, id)
	return nil
}

// providerFinalObservation reports an adapter's assertion that a request's
// counters are the provider's final count even though the turn did not
// complete. Only the OpenAI Responses adapter emits the provider_final reason
// (internal/provider/openai/responses_usage.go); Anthropic and Chat
// Completions reasons never carry that prefix.
func providerFinalObservation(o *seam.UsageObservation) bool {
	return o != nil && o.Scope == "request_cumulative" && strings.HasPrefix(o.Reason, "provider_final;")
}

func releasePolicy(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID, v seam.UsageAttemptView) error {
	if v.PolicyDecision == nil {
		return nil
	}
	unknownReservation := v.PolicyDecision.Outcome == policyUnavailable && v.Outcome == "admitted" && v.FinishedAt == nil && !v.NoEffectQualified
	if v.PolicyDecision.Outcome != policyAllowed && !unknownReservation {
		return nil
	}
	var effectMarked int
	var released sql.NullInt64
	var reserved int
	if err := tx.QueryRow(ctx, `SELECT effect_marked,released_at,reserved FROM usage_policy_decisions WHERE attempt_id=?`, string(id)).Scan(&effectMarked, &released, &reserved); err != nil {
		return err
	}
	if effectMarked != 0 {
		return errors.New("usage attempt effect was already reserved")
	}
	if released.Valid || reserved == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE usage_policy_decisions SET reserved=0,released_at=?,no_effect_qualified=1 WHERE attempt_id=? AND effect_marked=0 AND released_at IS NULL AND reserved=1`, time.Now().UTC().UnixNano(), string(id))
	return err
}
