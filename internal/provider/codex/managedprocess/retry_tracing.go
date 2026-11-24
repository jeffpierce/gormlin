package managedprocess

import "strings"

// retryTracingDirective makes codex app-server write its responses_retry WARN
// line ("stream disconnected - retrying sampling request (1/5 in 232.99s)...")
// to stderr. Codex hides the notification for its first retry and then sleeps
// until the server's Retry-After deadline, so this line is the only place the
// cause and the wait exist; appserver/stderr_retry.go turns it into a per-turn
// observation for the 'Waiting on OpenAI' card (gormlin_bugs:226, :227).
//
// TO TURN IT OFF: make withRetryTracing return env unchanged. Nothing else
// depends on the directive; without it the card still shows its quiet timer.
const retryTracingDirective = "codex_core::responses_retry=warn"

// withRetryTracing returns env with RUST_LOG carrying the retry directive,
// keeping any directives the operator already set. codexChildEnvironment gives
// one entry per key, so an existing RUST_LOG is replaced in place: appending a
// second entry would leave two in the child's environment block, and the
// Windows launch builds that block itself rather than through os/exec's dedupe.
func withRetryTracing(env []string) ([]string, string) {
	value := retryTracingDirective
	out := make([]string, 0, len(env)+1)
	for _, pair := range env {
		key, existing, ok := strings.Cut(pair, "=")
		if ok && strings.EqualFold(key, "RUST_LOG") {
			if strings.TrimSpace(existing) != "" {
				value = existing + "," + retryTracingDirective
			}
			continue
		}
		out = append(out, pair)
	}
	return append(out, "RUST_LOG="+value), value
}
