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

// w2ctx2 retry (Prime): assent ('Yes, perfect.', 'okay, yes', 'perfect') is a
// follow-up that keeps the previous turn's whiffs, though the gate still gives
// it no own whiff; thanks/ok/'nice' alone stay acknowledgements (w2fix R3).
func TestAssentIsAFollowUpNotAnAcknowledgement(t *testing.T) {
	for prompt, wantAck := range map[string]bool{
		"Yes, perfect.": false, "okay, yes": false, "perfect": false, "Yup.": false,
		"thanks": true, "thank you": true, "thx": true, "ok": true, "Okay.": true, "nice": true,
		"great job, thanks sandy!": true, "is that good?": true,
		// w2ctx2 a3 (Prime): thanks beside 'perfect' as the only assent word
		// closes the topic; thanks beside any other assent word does not.
		"ok perfect thanks": true, "perfect, thanks": true, "Perfect, thank you!": true, "thx, perfect": true,
		"thanks, yes": false, "yes perfect thanks": false, "perfect, yes": false,
	} {
		if got := WhiffPromptAcknowledgement(prompt); got != wantAck {
			t.Errorf("prompt %q: WhiffPromptAcknowledgement = %v, want %v", prompt, got, wantAck)
		}
	}
	for _, prompt := range []string{"Yes, perfect.", "okay, yes", "perfect"} {
		if promptEligibleForWhiff(prompt) {
			t.Errorf("assent %q got an own whiff", prompt)
		}
	}
}
