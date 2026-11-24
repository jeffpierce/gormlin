package bridge

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClassifyStartup(t *testing.T) {
	goal := func(action seam.GoalAction) json.RawMessage {
		return rawEnvelope(t, SchemaGoalsApply, "g", seam.GoalsRequest{ConversationID: "c", StandingAgentID: "a",
			Command: &seam.GoalCommand{Action: action, GoalID: "goal-1"}})
	}
	decode := func(raw json.RawMessage) Envelope {
		env, err := Decode("command", raw)
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	cases := []struct {
		name    string
		env     Envelope
		want    startupDecision
		control bool
	}{
		{"dag control", decode(rawEnvelope(t, seam.DAGControlSchema, "d", map[string]any{"action": "stop_run"})), startupQueue, true},
		{"goal pause", decode(goal(seam.GoalPause)), startupQueue, true},
		{"goal stop", decode(goal(seam.GoalStop)), startupQueue, true},
		{"goal resume", decode(goal(seam.GoalResume)), startupQueue, true},
		{"goal create", decode(goal(seam.GoalCreate)), startupQueue, false},
		{"roster read", decode(rawEnvelope(t, seam.WorkerRosterSchema, "r", seam.WorkerRosterRequest{Limit: 10})), startupQueue, false},
		{"catalog", decode(catalogEnvelope(t, "c", "")), startupQueue, false},
	}
	for _, tc := range cases {
		got := classifyStartup(tc.env)
		if got.decision != tc.want || got.control != tc.control {
			t.Errorf("%s: decision %v control %v, want %v %v", tc.name, got.decision, got.control, tc.want, tc.control)
		}
	}
}
