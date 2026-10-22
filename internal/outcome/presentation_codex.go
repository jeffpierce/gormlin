package outcome

import "github.com/jeffpierce/gormlin/internal/seam"

const codexRouteTypeID = "RT-OPENAI-SUBSCRIPTION-APPSERVER"

// codexTurnReason returns the closed reason a failed Codex turn reported
// (provider.codex TurnFailure), or "" for any other cause.
func codexTurnReason(ev seam.ClassificationEvidence) string {
	if ev.Binding == nil || ev.Binding.RouteTypeID != codexRouteTypeID || ev.Cause == nil ||
		ev.Cause.Source != "provider.codex" || ev.Cause.Type != "turn_failed" {
		return ""
	}
	return ev.Cause.Reason
}

// codexRejection words a failed Codex turn from Codex's own closed error
// code. Codex's sentence (for example a usage-limit reset time) stays in the
// cause detail; it is never interpolated here.
func codexRejection(ev seam.ClassificationEvidence) string {
	switch codexTurnReason(ev) {
	case "":
		return ""
	case "usage_limit_exceeded":
		return "Codex reports that this ChatGPT plan reached its Codex usage limit. The cause detail below has Codex's reset time; wait for it, or switch this conversation to another route."
	case "rate_limit_exceeded":
		return "Codex is rate limiting this account right now. Wait a moment before sending again."
	case "context_window_exceeded":
		return "Codex reports this conversation no longer fits the model's context window. Compact the conversation, or start a new one."
	case "session_budget_exceeded":
		return "Codex reports this thread reached its session budget. Start a new conversation, or compact this one."
	case "server_overloaded", "flex_unavailable":
		return "Codex reports its servers are overloaded. The turn did not complete; try again shortly."
	case "internal_server_error", "server_unavailable":
		return "Codex reported a server error from OpenAI. The turn did not complete; try again shortly."
	case "forbidden":
		return "Codex reports OpenAI refused this account access (HTTP 403). Check the ChatGPT plan's Codex access, then send again."
	case "http_connection_failed", "response_stream_connection_failed", "response_stream_disconnected", "response_too_many_failed_attempts":
		return "Codex could not keep a connection to OpenAI for this turn, even after retrying. Check the network, then send again."
	case "unauthorized":
		return "Codex reports its ChatGPT sign-in was rejected. Run `codex login` (Sign in with ChatGPT), then send again."
	case "bad_request":
		return "Codex reports OpenAI rejected this request as invalid. The cause detail below has Codex's explanation."
	case "policy_blocked":
		return "Codex stopped this turn under OpenAI's usage policy. The cause detail below has Codex's explanation."
	case "too_many_denials", "sandbox_error":
		return "Codex stopped this turn because its sandbox refused the work. The cause detail below has Codex's explanation."
	case "unreported":
		return "Codex ended this turn as failed without reporting a cause. The log line \"codex: turn failed\" has the turn coordinates."
	}
	return "Codex reported that this turn failed (" + codexTurnReason(ev) + "). The cause detail below has Codex's explanation."
}

// codexAccountHold marks failures only the account holder can clear.
func codexAccountHold(ev seam.ClassificationEvidence) bool {
	switch codexTurnReason(ev) {
	case "usage_limit_exceeded", "session_budget_exceeded", "unauthorized", "forbidden":
		return true
	}
	return false
}
