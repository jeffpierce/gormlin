package diag

import (
	"log/slog"
	"strings"
	"testing"
)

// The findings of the second review of PR #182, and the last-word rule they
// led to. Every value is made up.

func TestSecondReview1AValueThatEndsInASign(t *testing.T) {
	expectMasked(t, []maskCase{
		{"OPENAI_API_KEY=\n" + madeUp + "=", "OPENAI_API_KEY=\n<redacted>"},
		{"export SECRET_KEY=\n" + madeUp + "=\nPORT=80", "export SECRET_KEY=\n<redacted>\nPORT=80"},
		{"TOKEN=\n" + madeUp + ":\n", "TOKEN=\n<redacted>\n"},
		{"token:\n  " + madeUp + ":\n", "token:\n  <redacted>\n"},
		{"echo 'TOKEN=\n" + madeUp + "=' ok", "echo 'TOKEN=\n<redacted> ok"},
		{"TOKEN=\n" + madeUp + "= # from the vault", "TOKEN=\n<redacted> # from the vault"},
	})
	// With something after its sign the next line is an assignment of its own.
	expectShown(t, "GH_TOKEN=\nDB_HOST=db1", "[a]\ntoken =\nhost = db1", "credentials:\n  region: west")
}

func TestSecondReview2TokenCountsAreShown(t *testing.T) {
	for _, name := range strings.Fields(`auto_compact_tokens body_tokens codex_estimate_after_tokens context_window_price_tier_tokens
		estimated_body_tokens estimated_tool_tokens host_tool_catalog_tokens initial_tail_tokens ollama_prompt_eval_tokens prefix_tokens
		reply_allowance_tokens saved_history_tokens size_tokens start_tokens summary_window_bound_tokens tokens_in_estimate tokens_out_estimate
		tool_overhead_tokens tool_tokens window_price_tier_tokens text_tokens image_tokens audio_tokens accepted_prediction_tokens
		inputTokens CacheWrite5mTokens MAX_TOKENS tokens`) {
		expectShown(t, `{"`+name+`":48213,"ok":1}`, `{"`+name+`": 0}`, name+"=48213", name+": 48213", "{"+name+":48213}")
		if strings.Contains(name, "prompt") {
			continue // the unit event drops these for "prompt", as on main
		}
		if got, _ := scalarAttr(slog.Int(name, 48213)); got.Value.Kind() != slog.KindInt64 {
			t.Errorf("unit field %s became %s", spaced(name), got.Value)
		}
	}
	// A number under a credential's name can be a PIN, and only a number is a count.
	for _, name := range strings.Fields(`access_tokens refreshTokens ID_TOKENS auth_tokens oauth_tokens bearer_tokens bot_tokens BOTTOKENS api_tokens
		session_tokens csrf_tokens secret_tokens password_tokens apiKeyTokens cookie_tokens`) {
		for _, input := range []string{`{"` + name + `":48213}`, name + "=48213", name + ": 48213"} {
			for _, rule := range maskRules {
				if got := rule.today(input); strings.Contains(got, "48213") {
					t.Errorf("%s shows %s", rule.name, spaced(input))
				}
			}
		}
	}
	expectMasked(t, []maskCase{{`{"body_tokens":"` + madeUp + `"}`, `{"body_tokens":"<redacted>"}`}, {"body_tokens=" + madeUp, "body_tokens=<redacted>"}})
}

func TestSecondReview4AnErrorKeepsItsCause(t *testing.T) {
	expectShown(t, "open /home/u/.aws/credentials: permission denied", `open C:\u\.aws\credentials: Access is denied.`,
		"stat .git-credentials: no such file or directory", "getting credentials: exec: executable aws not found",
		"Failed to get credentials: token has expired", "anthropic: apply credential: keychain locked")
	expectMasked(t, []maskCase{
		{"credentials: " + madeUp + " denied", "credentials: <redacted> denied"},
		// Main hides these, so a word is not taken for prose.
		{"password: hunter denied", "password: <redacted> denied"}, {"refresh token: hunter denied", "refresh token: <redacted> denied"},
		// Neither is one word alone, or one after an equals sign.
		{"credentials: hunter", "credentials: <redacted>"}, {"PASSPHRASE=hunter npm run", "PASSPHRASE=<redacted> npm run"},
	})
}

func TestTheLastWordDecides(t *testing.T) {
	expectAsOnMain(t, "credential.helper=store", "GOOGLE_APPLICATION_CREDENTIALS_FILE=/x/y", "PASSWORD_MIN_LENGTH=12", "password_reauth_cause=expired",
		"authorization_origin=header", "credential_names: github", `{"secretary":"Alice","token_type":"bot","css-tokenizer":"1.2.3"}`)
}

// The token and credential names of Gormlin's own log calls, as they stand in
// the Go code (first argument of each key and value pair).
const logFields = `anchor_text_token_islands authorization_origin auto_compact_tokens body_tokens budget_tokens cache_read_tokens cached_tokens
	codec_returned_json_before_http_credential_application codex_estimate_after_tokens configured_window_tokens context_band_request_input_tokens
	context_threshold_tokens cookie_rows_unreadable counted_tokens credential_class credential_evidence credential_generation credential_ids
	credential_names credential_receipt_id credential_reference credential_reference_id credential_source credential_source_id credential_source_ids
	credentialpaths estimate_input_tokens estimate_tokens estimated_body_tokens estimated_input_tokens estimated_tokens
	estimated_tokens_after estimated_tokens_before estimated_tool_tokens fit_limit_tokens host_tool_catalog_tokens import_budget_tokens initial_tail_tokens
	input_budget_estimate_tokens input_budget_tokens input_token_limit input_tokens input_tokens_before_compaction last_request_input_tokens
	leased_credential_reference_id limit_tokens max_tokens max_tokens_clamped max_tokens_present max_tokens_requested max_tokens_sent
	measured_usable_tokens measured_window_tokens member_window_tokens new_input_tokens ollama_prompt_eval_tokens output_reserve_tokens
	output_token_limit output_tokens password_reauth password_reauth_cause pending_input_tokens prefix_tokens preparation_usable_tokens
	previous_context_tokens prompt_tokens reader_token_moved redacted_credential_values rejected_estimate_tokens reply_allowance_tokens
	reply_reserve_tokens requested_tokens required_window_tokens reserve_tokens route_coordinate_and_credential_generation_match saved_history_tokens
	size_tokens stale_input_tokens start_tokens summary_window_bound_tokens target_window_tokens token_expires_at token_limit_param token_origin tokens
	tokens_in_estimate tokens_out_estimate tool_overhead_tokens tool_tokens tools_window_tokens turn_input_tokens usable_tokens usage_input_tokens
	window_model_limit_tokens window_price_tier_tokens window_tokens`

func TestOwnLogFieldsReadAsOnMain(t *testing.T) {
	for _, name := range strings.Fields(logFields) {
		value := `"ref-7f3a"`
		if countName(name) {
			value = "48213"
		}
		line := `{"level":"INFO","` + name + `":` + value + `}`
		if want, _ := mainRedactText(line); want != line {
			t.Errorf("main hides %s", spaced(name))
		}
		for _, rule := range maskRules {
			if got := rule.today(line); got != line && (rule.name != "summary" || got != rule.reference(line)) {
				t.Errorf("%s hides %s", rule.name, spaced(name))
			}
		}
	}
}
