package routing

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
)

// costAttrs is the routing.choice part of a choice by expected cost:
// min_level (the decided level), chosen_by, the candidates as
// model:level:warm|cold:cost_usd, the inputs every cost came from, and for
// each warm candidate warm_cached model:cached/prefix (the part its own cache
// holds). A decision without costs adds nothing.
func costAttrs(pool Pool, d Decision) []any {
	if d.Cost == nil {
		return nil
	}
	in := d.Cost.Inputs
	attrs := []any{"min_level", d.Level, "member_level", pool.Members[d.Chosen].LevelOf(), "chosen_by", d.ChosenBy,
		"candidates", d.Cost.CandidatesText(), "prefix_tokens", in.PrefixTokens, "prefix_source", in.PrefixSource,
		"new_input_tokens", in.NewInputTokens, "pending_input_tokens", in.PendingTokens, "pending_source", in.PendingSource,
		"size_tokens", in.SizeTokens(), "expected_output", in.ExpectedOutput,
		"expected_output_source", in.ExpectedOutputSource, "ttl", in.WriteTTL}
	var warm []string
	for _, c := range d.Cost.Candidates {
		if c.Warm {
			warm = append(warm, c.Model+":"+strconv.FormatInt(c.CachedTokens, 10)+"/"+strconv.FormatInt(in.PrefixTokens, 10))
		}
	}
	if len(warm) > 0 {
		attrs = append(attrs, "warm_cached", "["+strings.Join(warm, ",")+"]")
	}
	if dropped := d.Cost.Dropped(); dropped > 0 || d.Cost.windowsChecked() {
		attrs = append(attrs, "dropped_would_force_compaction", dropped)
	}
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
		if c.Dropped != "" {
			log.Info("routing: candidate would force compaction", "receipt", true, "effect", "left out of the cost comparison",
				"decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model, "level", c.Level, "cause", c.Dropped,
				"window_tokens", c.WindowTokens, "usable_tokens", c.UsableTokens, "window_source", c.WindowSource,
				"size_tokens", d.Cost.Inputs.SizeTokens(), "guide_adjust_tokens", c.GuideAdjustTokens,
				"projected_size_tokens", d.Cost.Inputs.SizeTokens()+c.GuideAdjustTokens)
		}
		if c.WindowChecked && c.WindowTokens == 0 {
			log.Info("routing: candidate window unknown", "receipt", true, "effect", "kept in the cost comparison",
				"decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model, "level", c.Level, "cause", c.WindowUnknown)
		}
		if c.Unpriced != "" {
			log.Info("routing: candidate unpriced", "receipt", true, "effect", "left out of the cost comparison",
				"decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model, "level", c.Level, "cause", c.Unpriced)
		}
		if log.Enabled(ctx, slog.LevelDebug) {
			log.Debug("routing: cost candidate", "decision_point", decisionPoint, "pool", pool.Name, "vendor_model_id", c.Model,
				"level", c.Level, "warm", c.Warm, "cache_ttl", c.TTL, "last_served_s", c.LastServedSeconds, "cached_tokens", c.CachedTokens, "cost_usd", c.CostUSD,
				"unpriced", c.Unpriced, "window_tokens", c.WindowTokens, "usable_tokens", c.UsableTokens, "window_source", c.WindowSource)
		}
	}
}
