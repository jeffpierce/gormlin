package message

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// decisionFailed refuses a pooled send whose level the decision model could
// not decide: Ollama unreachable or too old, the pinned model missing, or the
// request timed out or came back unreadable. There is no fallback rule. This
// is the one WARN for the failure: the operator chose Auto or a pool and can
// act on the cause (start or update Ollama, download the model, or pick a
// model). Message text is never logged.
func (a *Authority) decisionFailed(cmd *seam.SendCommand, pool routing.Pool, state routing.DecisionState, verdict routing.Verdict,
	err error, revision seam.ConfigRevision, settings seam.GeneralSettings, log *slog.Logger) (currentRouteSelection, *poolPick) {
	cause, message := routing.DeciderRequestFailed, "The decision model could not decide this message's level."
	var failed *routing.DecideError
	if errors.As(err, &failed) {
		cause, message = failed.Cause, failed.Message
	}
	log.Warn("routing: decision failed", "receipt", true, "effect", "the send is refused and the chat says why",
		"decision_point", "route_choice", "pool_id", pool.ID, "pool", pool.Name, "cause", cause,
		"decision_endpoint", verdict.Endpoint, "decision_config_revision", verdict.ConfigRevision,
		"decider", routing.DeciderName, "decision_model", verdict.Model, "model_digest", verdict.Digest,
		"question_version", routing.QuestionVersion, "state_bytes", state.Bytes, "state_capped", state.Capped, "state_cut", state.Cut,
		"decision_latency_ms", verdict.LatencyMS, "work_latency_ms", verdict.WorkLatencyMS,
		"tier_latency_ms", verdict.TierLatencyMS, "effort_latency_ms", verdict.EffortLatencyMS, "timeout_ms", verdict.TimeoutMS, "model_loaded", verdict.ModelLoaded,
		"account_id", cmd.RouteModel.AccountID, "route_instance_id", cmd.RouteModel.RouteInstanceID, "config_revision", revision)
	typed := poolRefusal(cause, message)
	typed.UnderlyingCause.Source = "message.route_decision"
	return currentRouteSelection{revision: revision, settings: settings, failure: &typed}, nil
}
