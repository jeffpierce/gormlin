package seam

import "testing"

// The identity text is the entries' own text when the person gave no name, and
// gains one Person section naming them when they did.
func TestEffectiveInstructionsNamesThePersonOnlyWhenSet(t *testing.T) {
	var none *StandingAgentDefinition
	if got := none.EffectiveInstructions(); got != "" {
		t.Fatalf("nil definition = %q", got)
	}
	plain := &StandingAgentDefinition{Instructions: "Soul:\nS"}
	if got := plain.EffectiveInstructions(); got != "Soul:\nS" {
		t.Fatalf("no name = %q, want the entries unchanged", got)
	}
	named := &StandingAgentDefinition{Instructions: "Soul:\nS", PersonName: "Zoë"}
	if got := named.EffectiveInstructions(); got != "Soul:\nS\n\nPerson:\nThe person you work with asks to be called Zoë." {
		t.Fatalf("named = %q", got)
	}
	onlyName := &StandingAgentDefinition{PersonName: "李雷"}
	if got := onlyName.EffectiveInstructions(); got != "Person:\nThe person you work with asks to be called 李雷." {
		t.Fatalf("name without entries = %q", got)
	}
	if clone := CloneStandingAgentDefinition(named); clone.EffectiveInstructions() != named.EffectiveInstructions() {
		t.Fatalf("a cloned definition lost the name")
	}
}
