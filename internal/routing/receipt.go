package routing

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
)

// LogChoice is the routing.choice receipt: the decision's numbers and the
// chosen member, never message text. decisionPoint is route_choice for a chat
// message and dag_task for a DAG task. work_p is the work probability, p0..p3
// the level probabilities, gate which part of the rule decided the level,
// effort_p the effort probabilities and effort_judged their argmax (effort is
// the requested effort before admission clamps it to the model);
// an Auto choice by expected cost adds its candidates and inputs (costAttrs).
func LogChoice(ctx context.Context, log *slog.Logger, decisionPoint string, pool Pool, d Decision, v Verdict, state DecisionState, revision string) {
	m := pool.Members[d.Chosen].Route
	attrs := []any{"receipt", true, "decision_point", decisionPoint, "pool_id", pool.ID, "pool", pool.Name,
		"decision_endpoint", v.Endpoint, "decision_config_revision", v.ConfigRevision,
		"decider", DeciderName, "decision_model", v.Model, "model_digest", v.Digest, "question_version", QuestionVersion,
		"level", d.Level, "gate", v.Gate, "work_p", round3(v.WorkP),
		"p0", round3(v.P[0]), "p1", round3(v.P[1]), "p2", round3(v.P[2]), "p3", round3(v.P[3]),
		"score", round3(v.Score), "confidence", round3(v.Confidence), "rule", DecisionRule,
		"state_bytes", state.Bytes, "state_capped", state.Capped, "state_cut", state.Cut,
		"decision_latency_ms", v.LatencyMS, "work_latency_ms", v.WorkLatencyMS, "tier_latency_ms", v.TierLatencyMS,
		"effort_latency_ms", v.EffortLatencyMS, "timeout_ms", v.TimeoutMS,
		"model_loaded", v.ModelLoaded, "decision_processor", v.Processor, "decision_model_why", v.SelectionWhy, "member", m.VendorModelID, "member_index", d.Chosen, "members", len(pool.Members), "selection", d.Selection,
		"level_source", MemberLevelSource(pool, d.Chosen), "member_levels", memberLevels(pool), "account_id", m.AccountID,
		"route_instance_id", m.RouteInstanceID, "vendor_model_id", m.VendorModelID, "effort", d.Effort,
		"effort_source", d.EffortSource, "effort_judged", v.Effort, "effort_p", effortText(v.EffortP), "effort_rule", EffortRule, "image_count", state.ImageCount, "attachment_count", state.AttachmentCount,
		"continuation", state.Continuation, "fallback_enabled", pool.FallbackEnabled(), "config_revision", revision}
	log.Info("routing.choice", append(attrs, costAttrs(pool, d)...)...)
	logCostDetail(ctx, log, decisionPoint, pool, d)
	if log.Enabled(ctx, slog.LevelDebug) {
		log.Debug("routing: decision detail", "decision_point", decisionPoint, "pool", pool.Name, "level", d.Level,
			"gate", v.Gate, "work_p", v.WorkP, "p0", v.P[0], "p1", v.P[1], "p2", v.P[2], "p3", v.P[3], "score", v.Score)
	}
}

func round3(v float64) float64 { return float64(int64(v*1000+0.5)) / 1000 }

// effortText is effort_p: each effort with its probability, lowest first
// ("low:0.070,medium:0.370,high:0.400,xhigh:0.160").
func effortText(p [len(EffortLevels)]float64) string {
	parts := make([]string, len(p))
	for i, level := range EffortLevels {
		parts[i] = level + ":" + strconv.FormatFloat(round3(p[i]), 'f', 3, 64)
	}
	return strings.Join(parts, ",")
}
