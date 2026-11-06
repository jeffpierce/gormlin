package routing

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

// LogChoice is the routing.choice receipt: the decision's numbers and the
// chosen member, never message text. decisionPoint is route_choice for a chat
// message and dag_task for a DAG task. The full probabilities are DEBUG.
func LogChoice(ctx context.Context, log *slog.Logger, decisionPoint string, pool Pool, d Decision, v Verdict, state DecisionState, revision string) {
	m := pool.Members[d.Chosen].Route
	log.Info("routing.choice", "receipt", true, "decision_point", decisionPoint, "pool_id", pool.ID, "pool", pool.Name,
		"decider", DeciderName, "decision_model", v.Model, "model_digest", v.Digest, "question_version", QuestionVersion,
		"p_capable", round3(v.PCapable), "confidence", round3(v.Confidence), "threshold", CapableThreshold,
		"state_bytes", state.Bytes, "state_capped", state.Capped, "decision_latency_ms", v.LatencyMS,
		"timeout_ms", v.TimeoutMS, "model_loaded", v.ModelLoaded, "role", d.Role, "member", m.VendorModelID,
		"member_index", d.Chosen, "members", len(pool.Members), "selection", d.Selection,
		"role_source", MemberRoleSource(pool, d.Chosen), "member_roles", memberRoles(pool), "account_id", m.AccountID,
		"route_instance_id", m.RouteInstanceID, "vendor_model_id", m.VendorModelID, "effort", d.Effort,
		"effort_source", d.EffortSource, "image_count", state.ImageCount, "attachment_count", state.AttachmentCount,
		"continuation", state.Continuation, "fallback_enabled", pool.FallbackEnabled(), "config_revision", revision)
	if log.Enabled(ctx, slog.LevelDebug) {
		log.Debug("routing: decision probabilities", "decision_point", decisionPoint, "pool", pool.Name,
			"probabilities", probabilityText(v.Probabilities), "role", d.Role)
	}
}

func round3(v float64) float64 { return float64(int64(v*1000+0.5)) / 1000 }

// probabilityText is "capable=0.977,efficient=0.023", sorted by option.
func probabilityText(p map[string]float64) string {
	keys := make([]string, 0, len(p))
	for key := range p {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%.6f", key, p[key]))
	}
	return strings.Join(parts, ",")
}
