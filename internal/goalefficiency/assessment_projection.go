package goalefficiency

import (
	"context"
	"database/sql"
	"math/big"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type queryRows interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

func terminalSnapshots(all []seam.GoalAccountingSnapshot, a seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalAccountingSnapshot, string, string) {
	byID := map[seam.OpaqueID]seam.GoalAccountingSnapshot{}
	for _, s := range all {
		if s.GoalID == a.GoalID && s.GoalRevision == a.GoalRevision && s.CompletionReceiptID == a.CompletionReceiptID {
			byID[s.SnapshotID] = s
		}
	}
	if len(byID) == 0 {
		return nil, "unknown", "No retained completion accounting snapshot matches the accepted receipt and revision."
	}
	children := map[seam.OpaqueID]int{}
	for _, s := range byID {
		if s.PreviousSnapshotID != "" {
			if _, ok := byID[s.PreviousSnapshotID]; ok {
				children[s.PreviousSnapshotID]++
			}
		}
	}
	var terminals []seam.GoalAccountingSnapshot
	for id, s := range byID {
		if children[id] == 0 {
			terminals = append(terminals, s)
		}
	}
	if len(terminals) != 1 {
		return nil, "unknown", "Accounting snapshot lineage is branched or cyclic."
	}
	terminal := terminals[0]
	seen := map[seam.OpaqueID]bool{}
	for terminal.PreviousSnapshotID != "" {
		if seen[terminal.SnapshotID] {
			return nil, "unknown", "Accounting snapshot lineage contains a cycle."
		}
		seen[terminal.SnapshotID] = true
		prior, ok := byID[terminal.PreviousSnapshotID]
		if !ok {
			return nil, "unknown", "Accounting snapshot lineage has a missing predecessor."
		}
		terminal = prior
	}
	var chain []seam.GoalAccountingSnapshot
	cur := terminals[0]
	for {
		chain = append(chain, cur)
		if cur.PreviousSnapshotID == "" {
			break
		}
		cur = byID[cur.PreviousSnapshotID]
	}
	if len(chain) != len(byID) {
		return chain, "unknown", "Accounting snapshot lineage contains a disconnected cycle or branch."
	}
	if terminals[0].State != "settled" {
		return chain, "incomplete", "The latest completion accounting snapshot is provisional."
	}
	return chain, "complete", ""
}

func stateForEvidence(state string) string {
	if state == "complete" {
		return "unknown"
	}
	if state == "incomplete" || state == "unknown" {
		return state
	}
	return "unknown"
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
func overall(t, m seam.GoalEfficiencyMetricResult, hasT, hasM bool) (string, string) {
	states := []string{}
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
		if s == "unknown" {
			return "unknown", "At least one configured metric lacks complete evidence."
		}
	}
	for _, s := range states {
		if s != "eligible" {
			return "incomplete", "At least one configured metric has incomplete evidence."
		}
	}
	return "eligible", "All configured metrics have complete comparable evidence."
}
