package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedDAGAttemptBackfillsPausedChild(t *testing.T) {
	f := newGoalHoldFixture(t, "worker")
	admitted := f.admit("worker")
	var child seam.ChildAdmission
	if err := f.s.mutate(f.run.RunID, func(run *runDoc) error {
		_, attempt := run.attempt(admitted.AttemptID)
		child = *attempt.Admission
		attempt.OperationID = "legacy-worker-operation"
		attempt.State = "completed"
		run.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.control(seam.GoalPause, "pause", nil)
	runtime := goalruntime.New(f.goals, nil)
	runtime.SetGoalDAGRunReader(f.s)
	runtime.SetGoalChildAttributionSourceReader(f.s.conversations)
	for range 2 {
		id, state, held, err := runtime.HoldGoalChildConversation(f.ctx, child.Child.ConversationID)
		if err != nil || !held || id != f.goal.GoalID || state != seam.GoalPaused {
			t.Fatalf("retained DAG child hold: goal=%s state=%s held=%v err=%v", id, state, held, err)
		}
	}
	view, err := f.goals.ReadGoal(f.ctx, seam.GoalReadQuery{PrincipalID: f.endpoint.PrincipalID, GoalID: f.goal.GoalID, Limit: 1})
	if err != nil || len(view.Goals) != 1 || len(view.Goals[0].ChildWorkOriginIDs) != 1 {
		t.Fatalf("repeated recovery must leave one durable child link: %+v, %v", view.Goals, err)
	}
	f.control(seam.GoalResume, "resume", nil)
	reply, err := runtime.CaptureGoalExecution(f.ctx, seam.GoalExecutionCapture{OperationID: "later-wake", PrincipalID: f.endpoint.PrincipalID,
		StandingAgentID: child.Child.StandingAgentID, ConversationID: child.Child.ConversationID, WorkRole: "primary"})
	if err != nil || !reply.Selected || reply.Snapshot.GoalID != f.goal.GoalID || reply.Snapshot.WorkOriginID != child.WorkOriginID {
		t.Fatalf("retained DAG child attribution: %+v, %v", reply, err)
	}
	t.Log("retained DAG attempt restored the missing link while paused and captured the resumed wake")
}
