package routing

import "testing"

// The two question texts and the gate are what QuestionVersion names: a
// wording or rule change must bump the version, so receipts from different
// questions are never compared as equal. These are the texts measured on
// 2026-11-05 (route-level.v2).
func TestQuestionTextsArePinnedToTheirVersion(t *testing.T) {
	if QuestionVersion != "route-level.v2" {
		t.Fatalf("QuestionVersion = %q: update the pinned texts below with the new version", QuestionVersion)
	}
	pinned := map[string]string{
		WorkQuestionID: "Does this message ask the assistant to do some work, such as answer a question, write, explain, analyze or fix something? Greetings, remarks, reactions and small talk do not.",
		TierQuestionID: "How capable a model does this request need?",
	}
	got := map[string]string{WorkQuestionID: WorkQuestionInstructions, TierQuestionID: TierQuestionInstructions}
	for id, text := range pinned {
		if got[id] != text {
			t.Errorf("question %q = %q, want %q (bump QuestionVersion when a text changes)", id, got[id], text)
		}
	}
	legend := [Levels]string{
		"implement: greetings and remarks, short facts, rewording, and focused tasks with a clear spec (write, edit or fix code, answer a question)",
		"reconcile: review or combine finished work, compare options, ordinary analysis and summaries",
		"join: integrate several parts into one working whole, hard debugging across components, system design",
		"plan: plan a large piece of work, or orchestrate deep research across many sources",
	}
	if LevelLegend != legend {
		t.Errorf("LevelLegend = %q (bump QuestionVersion when the legend changes)", LevelLegend)
	}
	if WorkGate != 0.5 || DecisionRule != "work_gate_then_argmax" {
		t.Errorf("WorkGate = %v, DecisionRule = %q (bump QuestionVersion when the rule changes)", WorkGate, DecisionRule)
	}
}

// LevelFor: work below 0.5 is level 0 whatever the score says; at 0.5 or
// above the score's argmax decides (an exact tie goes to the lower level).
func TestLevelForGatesOnWorkThenTakesTheArgmax(t *testing.T) {
	remark := [Levels]float64{0.018, 0.05, 0.644, 0.288} // Jeff's 20:49 remark: level 2 by the score alone
	cases := []struct {
		workP float64
		p     [Levels]float64
		level int
		gate  string
	}{
		{0.152, remark, 0, GateWorkBelowHalf},
		{0.4999, remark, 0, GateWorkBelowHalf},
		{0.5, remark, 2, GateScore},
		{0.96, [Levels]float64{0.009, 0.078, 0.763, 0.15}, 2, GateScore},
		{0.99, [Levels]float64{0.001, 0.001, 0.232, 0.766}, 3, GateScore},
		{0.8, [Levels]float64{0.4, 0.4, 0.1, 0.1}, 0, GateScore},
	}
	for _, c := range cases {
		if level, gate := LevelFor(c.workP, c.p); level != c.level || gate != c.gate {
			t.Errorf("LevelFor(%v, %v) = %d %s, want %d %s", c.workP, c.p, level, gate, c.level, c.gate)
		}
	}
}
