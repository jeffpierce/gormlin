// ported from gormlin-app internal/palace/whiff_eligibility_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none for the two ported cases.
// divergences: R11 relevance floors are contract constants in v1. The
// quarry's TestPromptEligibilityStageUsesLiveAdmissionThreshold mutated the
// package-level AutoLinkThreshold var, which this port does not carry
// (whiff_contract.go's WhiffAdmissionThreshold is now a fixed constant, not
// a var). Replaced with TestPromptEligibilityStageAppliesLiveThreshold,
// which asserts the same load-bearing fact (decision.Applied always equals
// the live WhiffAdmissionThreshold()) without requiring a mutable knob.
package palace

import "testing"

func TestPromptEligibilityStageClassifiesPromptKinds(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		admit  bool
		reason WhiffReason
	}{
		{name: "substantive prose", prompt: "How do we make the palace recall path deterministic?", admit: true, reason: WhiffReasonAdmittedThreshold},
		{name: "imperative prose is not a command", prompt: "Make a plan for the next retrieval experiment", admit: true, reason: WhiffReasonAdmittedThreshold},
		{name: "run request is not a shell command", prompt: "Run an analysis of the current retrieval path", admit: true, reason: WhiffReasonAdmittedThreshold},
		{name: "greeting", prompt: "Hello there!", reason: WhiffReasonPromptIneligible},
		{name: "addressed greeting", prompt: "Hello, Sandy!", reason: WhiffReasonPromptIneligible},
		{name: "control", prompt: "go ahead", reason: WhiffReasonPromptIneligible},
		{name: "control envelope", prompt: "control: cancel", reason: WhiffReasonPromptIneligible},
		{name: "tool result json", prompt: `{"type":"tool_result","content":"done"}`, reason: WhiffReasonPromptIneligible},
		{name: "tool result marker", prompt: "tool_result: done", reason: WhiffReasonPromptIneligible},
		{name: "command", prompt: "git status --short", reason: WhiffReasonPromptIneligible},
		{name: "path command", prompt: `./scripts/check.ps1`, reason: WhiffReasonPromptIneligible},
		{name: "unknown structured input", prompt: `{"opaque":"payload"}`, reason: WhiffReasonPromptIneligible},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decision := NewPromptEligibilityStage(tt.prompt).Evaluate(nil)
			if decision.Admit != tt.admit {
				t.Fatalf("Admit = %v, want %v: %+v", decision.Admit, tt.admit, decision)
			}
			if decision.Reason != tt.reason {
				t.Fatalf("Reason = %q, want %q: %+v", decision.Reason, tt.reason, decision)
			}
			if decision.Stage != "prompt_eligibility" {
				t.Fatalf("Stage = %q, want prompt_eligibility", decision.Stage)
			}
		})
	}
}

func TestPromptEligibilityStageAppliesLiveThreshold(t *testing.T) {
	decision := NewPromptEligibilityStage("retrieve the graph walk receipt").Evaluate(nil)
	if decision.Applied != WhiffAdmissionThreshold() {
		t.Fatalf("Applied = %v, want live WhiffAdmissionThreshold() = %v", decision.Applied, WhiffAdmissionThreshold())
	}
}

func TestPromptEligibilityStageFailsClosed(t *testing.T) {
	for _, prompt := range []string{"", "\x00", "---", "```"} {
		decision := NewPromptEligibilityStage(prompt).Evaluate(nil)
		if decision.Admit {
			t.Fatalf("prompt %q admitted; malformed/empty input must fail closed: %+v", prompt, decision)
		}
		if decision.Reason != WhiffReasonPromptIneligible {
			t.Fatalf("prompt %q reason = %q, want %q", prompt, decision.Reason, WhiffReasonPromptIneligible)
		}
	}
}
