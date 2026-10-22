// ported from gormlin-app internal/palace/whiff_eligibility_contract_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; both cases exercise stages already ported with no
// Engine/View/Store dependency (PromptEligibilityStage,
// ContextRedundancyStage with a nil Embedder).
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates.
package palace

import "testing"

// TestWhiff_GreetingAndControlTurnReturnNothing exercises the prompt gate at
// its public constructor/Evaluate seam. Each suppressed turn has a paired
// positive control with exactly one added load-bearing signal. An admitted
// decision is the stage-level positive hit.
func TestWhiff_GreetingAndControlTurnReturnNothing(t *testing.T) {
	tests := []struct {
		name     string
		prompt   string
		positive string
	}{
		{
			name:     "greeting",
			prompt:   "hello",
			positive: "hello status",
		},
		{
			name:     "control",
			prompt:   "go ahead",
			positive: "go ahead, explain",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := &WhiffCandidate{
				Database: "contract",
				MemoryID: 1,
				Subject:  "retrieval result",
				Body:     tt.prompt,
			}
			decision := NewPromptEligibilityStage(tt.prompt).Evaluate(candidate)
			if decision.Admit {
				t.Fatalf("prompt %q: got Admit=true, want Admit=false: %+v", tt.prompt, decision)
			}
			if decision.Reason != WhiffReasonPromptIneligible {
				t.Fatalf("prompt %q: got Reason=%q, want Reason=%q: %+v", tt.prompt, decision.Reason, WhiffReasonPromptIneligible, decision)
			}

			positiveCandidate := *candidate
			positiveCandidate.Body = tt.positive
			positive := NewPromptEligibilityStage(tt.positive).Evaluate(&positiveCandidate)
			if !positive.Admit {
				t.Fatalf("positive control %q: got Admit=false, want Admit=true: %+v", tt.positive, positive)
			}
		})
	}
}

// TestWhiff_ContextAlreadyContainsAnswerReturnNothing exercises the real
// redundancy stage with an exact context-unit match. The positive control
// changes exactly one load-bearing token, green -> red, and must remain a
// hit.
func TestWhiff_ContextAlreadyContainsAnswerReturnNothing(t *testing.T) {
	const context = "The deployment ledger says the answer is green."

	tests := []struct {
		name      string
		prompt    string
		wantAdmit bool
		wantWhy   WhiffReason
	}{
		{
			name:      "answer already in context",
			prompt:    context,
			wantAdmit: false,
			wantWhy:   WhiffReasonContextRedundant,
		},
		{
			name:      "one load-bearing signal changed",
			prompt:    "The deployment ledger says the answer is red.",
			wantAdmit: true,
			wantWhy:   WhiffReasonAdmittedThreshold,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := &WhiffCandidate{
				Database: "contract",
				MemoryID: 1,
				Subject:  "deployment answer",
				Body:     tt.prompt,
			}
			eligibility := NewPromptEligibilityStage(tt.prompt).Evaluate(candidate)
			if !eligibility.Admit {
				t.Fatalf("positive eligibility fixture %q: got Admit=false, want Admit=true: %+v", tt.prompt, eligibility)
			}

			decision := NewWhiffRedundancyStage(context).Evaluate(candidate)
			if decision.Admit != tt.wantAdmit {
				t.Fatalf("prompt %q: got Admit=%v, want Admit=%v: %+v", tt.prompt, decision.Admit, tt.wantAdmit, decision)
			}
			if decision.Reason != tt.wantWhy {
				t.Fatalf("prompt %q: got Reason=%q, want Reason=%q: %+v", tt.prompt, decision.Reason, tt.wantWhy, decision)
			}
		})
	}
}
