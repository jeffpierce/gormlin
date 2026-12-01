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
