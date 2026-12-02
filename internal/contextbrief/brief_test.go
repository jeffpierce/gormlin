package contextbrief

import (
	"strings"
	"testing"
)

func TestInstructionsNameEveryHeading(t *testing.T) {
	if shape := Check(SummaryInstruction); !shape.Complete() {
		t.Fatalf("the summary instruction's template lacks headings %v, empty %v", shape.Missing, shape.Empty)
	}
	for _, heading := range Headings {
		if !strings.Contains(HandoffInstruction, heading+" (") {
			t.Fatalf("the handoff instruction does not name %s", heading)
		}
	}
}

func TestCheckCountsOnlyLineStartHeadings(t *testing.T) {
	brief := strings.Join([]string{
		"## REQUESTS", "- \"fix it\" (2026-12-02T18:35:00Z)",
		"**Rulings:** none",
		"1. NOW: running go test",
		"PLAN - finish, then report",
		"In-flight: none",
		"FACTS (observed): exit 0",
		"> CHANGES: none",
		"Dead_ends: none. OPEN QUESTIONS: none. WHERE TO LOOK: none.",
	}, "\n")
	shape := Check(brief)
	if strings.Join(shape.Missing, ",") != "OPEN QUESTIONS,WHERE TO LOOK" || len(shape.Empty) != 0 {
		t.Fatalf("missing %v, empty %v, present %v", shape.Missing, shape.Empty, shape.Present)
	}
	quoted := Check("RULINGS:\n- \"put REQUESTS: and NOW: in the brief\" (time unknown)\nThe plan changed.\nNowhere: x")
	if strings.Join(quoted.Present, ",") != "RULINGS" {
		t.Fatalf("inline or quoted mentions read as headings: %v", quoted.Present)
	}
	if empty := Check("REQUESTS:\nRULINGS: none\n"); strings.Join(empty.Empty, ",") != "REQUESTS" || empty.Complete() {
		t.Fatalf("an empty heading must be reported: %+v", empty)
	}
	if none := Check(""); none.Present == nil || none.Missing == nil || none.Empty == nil {
		t.Fatal("a checked brief must report non-nil lists")
	}
}

func TestCheckCarryNamesDroppedItems(t *testing.T) {
	previous := "REQUESTS:\n- \"fix the compaction prompt for small models\" (2026-12-02T18:35:00Z)\n" +
		"RULINGS:\n- \"do not push the branch anywhere\" (time unknown)\n- \"keep the WARN, never refuse a brief\" (18:40)\n" +
		"NOW: testing\nIN FLIGHT:\n- job 07dd0ed24330eaa9 running; DAG run run-9a7c5b77 task brief-a2\nFACTS: none"
	next := "REQUESTS:\n- \"fix the compaction prompt for small models\": done, commit abc1234\n" +
		"RULINGS:\n- \"do not push the branch anywhere\" (time unknown)\nIN FLIGHT:\n- job 07dd0ed24330eaa9 finished\nFACTS: none"
	carry := CheckCarry(previous, next)
	want := []string{"RULINGS: \"keep the WARN, never refuse a brief\"", "IN FLIGHT: run-9a7c5b77", "IN FLIGHT: brief-a2"}
	if carry.Checked != 6 || strings.Join(carry.Dropped, "|") != strings.Join(want, "|") {
		t.Fatalf("checked %d dropped %q", carry.Checked, carry.Dropped)
	}
	if old := CheckCarry("An older prose summary mentioning \"some quoted words here\".", "x"); old.Checked != 0 {
		t.Fatalf("a summary without headings has no items: %+v", old)
	}
}

func TestLeadReadsTheSectionsFirstLine(t *testing.T) {
	if got := Lead("REQUESTS: none\nNOW:\n- editing plan.go for the tail fix\nPLAN: x", "NOW"); got != "editing plan.go for the tail fix" {
		t.Fatalf("lead %q", got)
	}
	if got := Lead("no brief here", "NOW"); got != "" {
		t.Fatalf("lead %q", got)
	}
}
