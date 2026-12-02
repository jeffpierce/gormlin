package palace

import "testing"

// w2ctx2 delta 2: a question opening with 'where' or 'which' is not a shell
// command (isCommandShaped declined it on 438aa4c41 and jeff:58 was missed).
// delta 3: 'thanks' and 'ok' are acknowledgements like 'nice', not control
// words; continuations like 'go ahead' stay control words.
func TestFollowUpPromptReasons(t *testing.T) {
	for prompt, want := range map[string]WhiffReason{
		"where did the restart rule come from?":       WhiffReasonAdmittedThreshold,
		"which config changes need a restart?":        WhiffReasonAdmittedThreshold,
		"Where do we keep the Chef conventions again": WhiffReasonAdmittedThreshold,
		"thanks":                  WhiffReasonPromptAcknowledgement,
		"Thanks!":                 WhiffReasonPromptAcknowledgement,
		"thank you":               WhiffReasonPromptAcknowledgement,
		"thx":                     WhiffReasonPromptAcknowledgement,
		"ok":                      WhiffReasonPromptAcknowledgement,
		"Okay.":                   WhiffReasonPromptAcknowledgement,
		"ok thanks":               WhiffReasonPromptAcknowledgement,
		"go ahead":                WhiffReasonPromptIneligible,
		"git status":              WhiffReasonPromptIneligible,
		"ok do that":              WhiffReasonAdmittedThreshold,
		"Yes, do it.":             WhiffReasonAdmittedThreshold,
		"thanks for the WSLg fix": WhiffReasonAdmittedThreshold,
	} {
		if got := NewPromptEligibilityStage(prompt).Evaluate(nil).Reason; got != want {
			t.Errorf("prompt %q: reason %q, want %q", prompt, got, want)
		}
		if ack := WhiffPromptAcknowledgement(prompt); ack != (want == WhiffReasonPromptAcknowledgement) {
			t.Errorf("prompt %q: WhiffPromptAcknowledgement = %v", prompt, ack)
		}
	}
}
