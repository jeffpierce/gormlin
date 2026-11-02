package routing

import "log/slog"

// LogChoice is the routing.choice receipt: lengths and flags, never text.
// decisionPoint is route_choice for a chat message and dag_task for a DAG task.
func LogChoice(log *slog.Logger, decisionPoint string, pool Pool, d Decision, sig Signals, revision string) {
	m := pool.Members[d.Chosen].Route
	log.Info("routing.choice", "receipt", true, "decision_point", decisionPoint, "pool_id", pool.ID, "pool", pool.Name,
		"member_index", d.Chosen, "members", len(pool.Members), "account_id", m.AccountID,
		"route_instance_id", m.RouteInstanceID, "vendor_model_id", m.VendorModelID,
		"rule", d.Rule, "tier", d.Tier, "effort", d.Effort, "effort_source", d.EffortSource,
		"message_chars", sig.MessageChars, "image_count", sig.ImageCount, "document_count", sig.DocumentCount,
		"continuation", sig.Continuation, "hint", sig.Hint, "fallback_enabled", pool.FallbackEnabled(),
		"config_revision", revision)
}
