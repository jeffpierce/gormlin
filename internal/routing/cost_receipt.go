package routing

import (
	"context"
	"log/slog"
)

// costAttrs is the routing.choice part of a choice by expected cost:
// min_level (the decided level), chosen_by, the candidates as
// model:level:warm|cold:cost_usd and the inputs every cost came from. A
// decision without costs adds nothing.
func costAttrs(pool Pool, d Decision) []any {
	if d.Cost == nil {
		return nil
	}
	in := d.Cost.Inputs
	attrs := []any{"min_level", d.Level, "member_level", pool.Members[d.Chosen].LevelOf(), "chosen_by", d.ChosenBy,
		"candidates", d.Cost.CandidatesText(), "prefix_tokens", in.PrefixTokens, "prefix_source", in.PrefixSource,
		"new_input_tokens", in.NewInputTokens, "expected_output", in.ExpectedOutput,
		"expected_output_source", in.ExpectedOutputSource, "ttl", in.WriteTTL}
	if d.Cost.Why != "" {
		attrs = append(attrs, "cost_why", d.Cost.Why)
	}
	return attrs
}

// logCostDetail writes one receipt per candidate that could not be priced
// (its typed cause; it dropped out of the comparison), and with
// --debug=routing each candidate's warmth and cost.
func logCostDetail(ctx context.Context, log *slog.Logger, decisionPoint string, pool Pool, d Decision) {
	if d.Cost == nil {
		return
	}
	for _, c := range d.Cost.Candidates {
		if c.Unpriced != "" {
			log.Info("routing: candidate unpriced", "receipt", true, "effect", "left out of the cost comparison",
				"decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model, "level", c.Level, "cause", c.Unpriced)
		}
		if log.Enabled(ctx, slog.LevelDebug) {
			log.Debug("routing: cost candidate", "decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model,
				"level", c.Level, "warm", c.Warm, "cache_ttl", c.TTL, "last_served_s", c.LastServedSeconds, "cost_usd", c.CostUSD,
				"unpriced", c.Unpriced)
		}
	}
}
