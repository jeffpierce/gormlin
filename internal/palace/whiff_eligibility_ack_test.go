package palace

import "testing"

// A bare acknowledgement gets no whiffs of its own (w2rank_review2 R3: 'nice'
// injected six on c25eb8ffe while 'thx' and 'yep' were declined). A short
// prompt that names something is still a query.
func TestAcknowledgementPromptsAreIneligible(t *testing.T) {
	for _, prompt := range []string{"nice", "Nice!", "great", "awesome", "perfect", "sweet", "cool", "lol", "hmm",
		"very nice", "great job, thanks", "Cool, thank you Sandy!", "wow"} {
		if promptEligibleForWhiff(prompt) {
			t.Errorf("acknowledgement %q is eligible for a whiff", prompt)
		}
	}
	for _, prompt := range []string{"birthday?", "nice weather for the WSL rebuild", "cool down timer", "great, now fix the DAG admission"} {
		if !promptEligibleForWhiff(prompt) {
			t.Errorf("real prompt %q was declined", prompt)
		}
	}
}

// The gate's receipt names an acknowledgement as one (w2fix D5; 'thanks' since
// w2ctx2 delta 3); control words and greetings keep prompt_ineligible.
func TestAcknowledgementDeclineHasItsOwnReason(t *testing.T) {
	for prompt, want := range map[string]WhiffReason{"nice": WhiffReasonPromptAcknowledgement,
		"great job, thanks": WhiffReasonPromptAcknowledgement, "is that good?": WhiffReasonPromptAcknowledgement,
		"thanks": WhiffReasonPromptAcknowledgement, "hello": WhiffReasonPromptIneligible, "git status": WhiffReasonPromptIneligible,
		"birthday?": WhiffReasonAdmittedThreshold} {
		if got := NewPromptEligibilityStage(prompt).Evaluate(nil).Reason; got != want {
			t.Errorf("prompt %q: reason %q, want %q", prompt, got, want)
		}
	}
}
