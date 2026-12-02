package contextbrief

import (
	"strings"
	"testing"
)

func TestSummaryInstructionWritesEveryHeading(t *testing.T) {
	if shape := Check(SummaryInstruction); !shape.Complete() {
		t.Fatalf("the summary instruction's template lacks headings %v", shape.Missing)
	}
	for _, heading := range Headings {
		if !strings.Contains(HandoffInstruction, heading+" (") {
			t.Fatalf("the handoff instruction does not name %s", heading)
		}
	}
}

func TestCheckFindsHeadingsAsModelsWriteThem(t *testing.T) {
	brief := strings.Join([]string{
		"## REQUESTS", "- \"fix it\" (2026-12-02T18:35:00Z)",
		"**Rulings:** none",
		"1. NOW: running go test",
		"Plan - finish, then report",
		"In-flight: none",
		"FACTS (observed): exit 0",
		"> CHANGES: none",
		"Dead_ends: none. OPEN QUESTIONS: none.",
	}, "\n")
	shape := Check(brief)
	if strings.Join(shape.Missing, ",") != "WHERE TO LOOK" {
		t.Fatalf("missing %v, present %v", shape.Missing, shape.Present)
	}
	if len(shape.Present) != len(Headings)-1 || shape.Present[0] != "REQUESTS" {
		t.Fatalf("present %v", shape.Present)
	}
}

func TestCheckIgnoresProseThatStartsWithAHeadingWord(t *testing.T) {
	shape := Check("Now I am editing plan.go.\nNOWHERE: x\nThe plan changed.\nfacts are facts")
	if len(shape.Present) != 0 || len(shape.Missing) != len(Headings) {
		t.Fatalf("prose read as headings: %v", shape.Present)
	}
	if empty := Check(""); empty.Present == nil || empty.Missing == nil {
		t.Fatal("a checked brief must report non-nil lists")
	}
}
