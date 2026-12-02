package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreInboxStarted parks an inbox-started turn whose sequence 0 carries the
// parent steer's link (dispatch.go via initialWorkingTurn) and restores it over
// the runtime working turns the conversation store hands back.
func restoreInboxStarted(t *testing.T, live, durable *seam.WorkingTurnSequence, cmd seam.SendCommand) (*dispatchJob, error) {
	t.Helper()
	job := &dispatchJob{op: &opState{operationID: "operation"}, usageAttemptIDs: []seam.OpaqueID{"previous-attempt"},
		working: live, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	prepared, err := makePolicyParkPreparation(job, "pending-attempt", policyCheckpointState{
		Pending:   policyRequestState{Input: cmd.Input},
		Canonical: policyRequestState{WorkingTurns: live},
		Stream:    policyStreamState{StreamID: "stream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodePolicyCheckpoint(prepared.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}, Workspace: &seam.AcceptedWorkspace{Path: "."}, RequestSettings: &seam.ModelRequestSettings{}}
	return restoredPolicyJob(seam.PolicyParkContinuation{ParkID: "pending-attempt", Checkpoint: prepared.Checkpoint, Accepted: accepted, Command: cmd},
		state, seam.PolicyParkRuntime{WorkingTurns: durable}, &fakeSink{})
}

// Prime item 9(a): an inbox-started turn parked after a tool round restores.
// The durable reader (conversation/working_turns.go readWorkingTurns) rebuilds
// sequence 0 from the accepted input without links, so restore must add the
// batch's links back before comparing with the checkpoint. At revision 0 the
// runtime has no turns and sequence 0 is rebuilt whole (policy_restore.go).
func TestRestoredInboxStartedTurnMatchesItsCheckpoint(t *testing.T) {
	cmd := startCommand([]seam.InboxItem{startItem("steer", seam.InboxOriginAgent, startParent, "use the other table")})
	round := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tool round")}
	live := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{initialWorkingTurn(cmd, nil), round}}
	durable := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: cmd.Input}, round}}
	for name, tc := range map[string]struct{ live, durable *seam.WorkingTurnSequence }{
		"after a tool round (reloaded journal)": {live, durable},
		"revision 0 (no journal rows)":          {&seam.WorkingTurnSequence{Turns: live.Turns[:1]}, nil},
	} {
		restored, err := restoreInboxStarted(t, tc.live, tc.durable, cmd)
		if err != nil {
			t.Fatalf("%s: inbox-started turn did not restore: %v", name, err)
		}
		links := restored.working.Turns[0].ControlLinks
		if len(links) != 1 || links[0].InboxSourceRef != startParent || links[0].InboxOrigin != seam.InboxOriginAgent {
			t.Fatalf("%s: restored sequence 0 lost the sender: %+v", name, links)
		}
	}
	// Content still has to match: a different durable input is refused.
	other := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("other")}, round}}
	if _, err := restoreInboxStarted(t, live, other, cmd); err == nil {
		t.Fatal("a durable sequence 0 with different input restored")
	}
}
