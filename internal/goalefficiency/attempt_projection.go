package goalefficiency

import (
	"context"
	"fmt"
	"math/big"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func completionUsage(ctx context.Context, goals seam.GoalAuthority, specs seam.GoalSpecRevisionReader,
	chain []seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalAccountingSnapshot, []seam.GoalAttemptAccounting, string, string) {
	allSnapshots := make([]seam.GoalAccountingSnapshot, 0)
	attempts := make([]seam.GoalAttemptAccounting, 0)
	state, reason := "complete", ""
	for _, accepted := range chain {
		var retained []seam.GoalAccountingSnapshot
		if reader, ok := specs.(interface {
			ReadEfficiencyCompletionEvidence(context.Context, seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalAccountingSnapshot, error)
		}); ok {
			var err error
			retained, err = reader.ReadEfficiencyCompletionEvidence(ctx, accepted)
			if err != nil {
				return allSnapshots, attempts, "unavailable", "Could not read usage for a linked completion."
			}
		} else {
			page, err := goals.ReadGoal(ctx, seam.GoalReadQuery{GoalID: accepted.GoalID, PrincipalID: accepted.PrincipalID, Limit: 1})
			if err != nil || len(page.Goals) != 1 {
				return allSnapshots, attempts, "unavailable", "A linked goal accounting projection is unavailable."
			}
			retained = page.Goals[0].CompletionAccounting
		}
		snapshots, snapshotState, snapshotReason := terminalSnapshots(retained, accepted)
		if snapshotState != "complete" {
			if snapshotState == "unavailable" {
				state = "unavailable"
			} else if state != "unavailable" {
				state = "incomplete"
			}
			reason = snapshotReason
		}
		allSnapshots = append(allSnapshots, snapshots...)
		if len(snapshots) == 0 {
			continue
		}
		latest := snapshots[0]
		if latest.Accounting.Coverage != "complete" || len(latest.Accounting.UnallocatedAttemptIDs) != 0 {
			state = "incomplete"
			reason = "A linked completion has incomplete or unallocated usage coverage."
		}
		attempts = append(attempts, latest.Accounting.Attempts...)
	}
	// Newer accepted work was collected first. If a retry or rework
	// references the same paid attempt, count it once at its newest value.
	seen := make(map[seam.OpaqueID]bool, len(attempts))
	unique := attempts[:0]
	for _, attempt := range attempts {
		id := attempt.Membership.AttemptID
		if id == "" {
			return allSnapshots, unique, "incomplete", "An unallocated charge cannot be counted separately."
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, attempt)
		}
	}
	if len(unique) == 0 && state == "complete" {
		return allSnapshots, unique, "unavailable", "There are no attributed attempts to measure."
	}
	return allSnapshots, unique, state, reason
}

func tokenAttemptResult(b *seam.GoalEfficiencyTokenBaseline, attempts []seam.GoalAttemptAccounting, snapshots []seam.GoalAccountingSnapshot, state, reason string, comparable bool) seam.GoalEfficiencyMetricResult {
	if b == nil {
		return seam.GoalEfficiencyMetricResult{State: "unconfigured", Coverage: "not_configured", AccountingSnapshotIDs: snapshotIDs(snapshots)}
	}
	out := seam.GoalEfficiencyMetricResult{State: stateForEvidence(state), Metric: b.Metric, Baseline: stringPtr(b.Value), Coverage: state, Reason: reason, AccountingSnapshotIDs: snapshotIDs(snapshots)}
	if !comparable {
		out.State, out.Coverage, out.Reason = "incomparable", "incomparable", "Linked completion scopes or complexity do not match the rubric."
		return out
	}
	if state != "complete" {
		return out
	}
	var total int64
	for _, attempt := range attempts {
		if attempt.Coverage != "complete" {
			out.State, out.Coverage, out.Reason = "incomplete", attempt.Coverage, "A linked attempt has incomplete usage coverage."
			return out
		}
		value := counter(attempt.Counters, b.Metric)
		if value == nil && attempt.NoEffectQualified {
			continue
		}
		if value == nil {
			out.State, out.Coverage, out.Reason = "unavailable", "unavailable", "A linked attempt lacks the configured token counter."
			return out
		}
		total += *value
	}
	observed := fmt.Sprint(total)
	out.Observed, out.Ratio, out.State, out.Coverage = &observed, ratio(observed, b.Value), "eligible", "complete"
	return out
}

func moneyAttemptResult(b *seam.GoalEfficiencyMoneyBaseline, attempts []seam.GoalAttemptAccounting, snapshots []seam.GoalAccountingSnapshot, state, reason string, comparable bool) seam.GoalEfficiencyMetricResult {
	if b == nil {
		return seam.GoalEfficiencyMetricResult{State: "unconfigured", Coverage: "not_configured", AccountingSnapshotIDs: snapshotIDs(snapshots)}
	}
	out := seam.GoalEfficiencyMetricResult{State: stateForEvidence(state), Kind: b.Kind, Currency: b.Currency, Baseline: stringPtr(b.Value), Coverage: state, Reason: reason, AccountingSnapshotIDs: snapshotIDs(snapshots)}
	if !comparable {
		out.State, out.Coverage, out.Reason = "incomparable", "incomparable", "Linked completion scopes or complexity do not match the rubric."
		return out
	}
	if state != "complete" {
		return out
	}
	var sum big.Rat
	for _, attempt := range attempts {
		if attempt.Coverage != "complete" {
			out.State, out.Coverage, out.Reason = "incomplete", attempt.Coverage, "A linked attempt has incomplete usage coverage."
			return out
		}
		amount, found, valid := attemptMoney(attempt, b)
		if !valid {
			out.State, out.Coverage, out.Reason = "unavailable", "unavailable", "A linked attempt has incomplete or ambiguous monetary evidence."
			return out
		}
		if !found && attempt.NoEffectQualified {
			continue
		}
		if !found {
			out.State, out.Coverage, out.Reason = "unavailable", "unavailable", "A linked attempt lacks the configured monetary measure."
			return out
		}
		value, ok := new(big.Rat).SetString(amount)
		if !ok {
			out.State, out.Coverage, out.Reason = "unavailable", "unavailable", "A linked monetary amount is invalid."
			return out
		}
		sum.Add(&sum, value)
	}
	observed := sum.RatString()
	out.Observed, out.Ratio, out.State, out.Coverage = &observed, ratio(observed, b.Value), "eligible", "complete"
	return out
}

func attemptMoney(attempt seam.GoalAttemptAccounting, baseline *seam.GoalEfficiencyMoneyBaseline) (string, bool, bool) {
	var match string
	count := 0
	for _, valuation := range attempt.Valuations {
		if valuation.Kind != baseline.Kind {
			continue
		}
		if valuation.State != seam.UsageValuationEstimated || valuation.Estimate == nil || valuation.Estimate.Amount == nil || valuation.Estimate.Currency == nil || *valuation.Estimate.Currency != baseline.Currency || valuation.Estimate.Coverage != "complete" {
			return "", false, false
		}
		match = *valuation.Estimate.Amount
		count++
	}
	if count == 0 {
		return "", false, true
	}
	return match, true, count == 1
}

func linkedCompletions(chain []seam.GoalEfficiencyAcceptanceEvent, snapshots []seam.GoalAccountingSnapshot) []seam.GoalEfficiencyCompletion {
	out := make([]seam.GoalEfficiencyCompletion, 0, len(chain))
	for _, accepted := range chain {
		item := seam.GoalEfficiencyCompletion{GoalID: accepted.GoalID, GoalRevision: accepted.GoalRevision, SpecDigest: accepted.SpecDigest, CompletionReceiptID: accepted.CompletionReceiptID, AccountingSnapshotIDs: make([]seam.OpaqueID, 0)}
		for _, snapshot := range snapshots {
			if snapshot.GoalID == accepted.GoalID && snapshot.GoalRevision == accepted.GoalRevision && snapshot.CompletionReceiptID == accepted.CompletionReceiptID {
				item.AccountingSnapshotIDs = append(item.AccountingSnapshotIDs, snapshot.SnapshotID)
			}
		}
		out = append(out, item)
	}
	return out
}
