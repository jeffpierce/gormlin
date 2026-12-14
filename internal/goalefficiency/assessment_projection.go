package goalefficiency

import (
	"math/big"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Goal accounting appends complete replacements. The newest snapshot of
// the selected completion already includes any corrections to earlier ones.
func terminalSnapshots(all []seam.GoalAccountingSnapshot, a seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalAccountingSnapshot, string, string) {
	for i := len(all) - 1; i >= 0; i-- {
		s := all[i]
		if s.GoalID != a.GoalID || s.GoalRevision != a.GoalRevision || s.CompletionReceiptID != a.CompletionReceiptID {
			continue
		}
		if s.State != "settled" {
			return all[i : i+1], "incomplete", "The latest completion accounting snapshot is provisional."
		}
		return all[i : i+1], "complete", ""
	}
	return nil, "unavailable", "This completion has no saved usage."
}

func stateForEvidence(state string) seam.GoalEfficiencyState {
	if state == "complete" {
		// Complete evidence is judged by the metric calculation that follows.
		return seam.GoalEfficiencyEligible
	}
	return seam.GoalEfficiencyState(state)
}

func counter(c seam.UsageCounters, metric string) *int64 {
	switch metric {
	case "input_tokens":
		return c.InputTokens
	case "output_tokens":
		return c.OutputTokens
	case "cache_read_tokens":
		return c.CacheReadTokens
	case "cache_write_tokens":
		return c.CacheWriteTokens
	case "cache_write_5m_tokens":
		return c.CacheWrite5mTokens
	case "cache_write_1h_tokens":
		return c.CacheWrite1hTokens
	case "reasoning_tokens":
		return c.ReasoningTokens
	case "total_tokens":
		return c.TotalTokens
	}
	return nil
}
func snapshotIDs(snaps []seam.GoalAccountingSnapshot) []seam.OpaqueID {
	out := make([]seam.OpaqueID, 0, len(snaps))
	for _, s := range snaps {
		out = append(out, s.SnapshotID)
	}
	return out
}
func stringPtr(v string) *string { return &v }
func ratio(a, b string) *string {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		return nil
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok || y.Sign() <= 0 {
		return nil
	}
	z := new(big.Rat).Quo(x, y).RatString()
	return &z
}
func overall(t, m seam.GoalEfficiencyMetricResult, hasT, hasM bool) (seam.GoalEfficiencyState, string) {
	states := []seam.GoalEfficiencyState{}
	if hasT {
		states = append(states, t.State)
	}
	if hasM {
		states = append(states, m.State)
	}
	for _, s := range states {
		if s == "incomparable" {
			return "incomparable", "Configured scope or complexity is not comparable."
		}
	}
	for _, s := range states {
		if s == "unavailable" {
			return "unavailable", "At least one configured metric lacks complete evidence."
		}
	}
	for _, s := range states {
		if s != "eligible" {
			return "incomplete", "At least one configured metric has incomplete evidence."
		}
	}
	return "eligible", "All configured metrics have complete comparable evidence."
}
