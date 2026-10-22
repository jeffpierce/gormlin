package dag

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func resultRef(id, kind string, operation seam.OpaqueID, outcome seam.Outcome, sequence int64) seam.DAGResultRef {
	return seam.DAGResultRef{ResultID: seam.OpaqueID(id), ReceiptID: seam.OpaqueID(id + "-receipt"), Sequence: sequence, Source: seam.ChildResultSource{Kind: kind, OperationID: operation}, Outcome: outcome}
}
func checkEffective(t *testing.T, f *chainFixture, task seam.DAGTaskSnapshot, want seam.OpaqueID) {
	t.Helper()
	read, err := f.l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	got, err := (&Store{conversations: f.s}).readEffectiveResultID(context.Background(), read, task)
	if err != nil || got != want {
		t.Fatalf("effective=%q want=%q err=%v", got, want, err)
	}
	task.EffectiveResultID = got
	wire, _ := json.Marshal(task)
	var object map[string]any
	json.Unmarshal(wire, &object)
	if want == "" {
		if _, ok := object["effective_result_id"]; ok {
			t.Fatal("unqualified pointer published")
		}
	} else if object["effective_result_id"] != string(want) {
		t.Fatal("qualified pointer lost")
	}
}
func TestQueryEffectiveResultReusesLifecycleAuthority(t *testing.T) {
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	f.finish(t, first, seam.OutcomeCompleted, "original completed")
	task := seam.DAGTaskSnapshot{CurrentAttemptID: "current", Attempts: []seam.DAGAttemptSnapshot{
		{AttemptID: "historical", State: "completed", WorkOriginID: f.child.WorkOriginID, Results: []seam.DAGResultRef{resultRef("historical", "recovered_completion", first.OperationID, seam.OutcomeCompleted, 999)}},
		{AttemptID: "current", State: "completed", WorkOriginID: f.child.WorkOriginID, Results: []seam.DAGResultRef{
			resultRef("completed", "provider_result", first.OperationID, seam.OutcomeCompleted, 1),
			resultRef("retirement", "recovery_retirement", first.OperationID, seam.OutcomeHeld, 100),
			resultRef("foreign", "recovered_completion", "foreign-operation", seam.OutcomeCompleted, 101)}}}}
	checkEffective(t, f, task, "completed")
	task.Attempts[1].Results = append(task.Attempts[1].Results, resultRef("recovered", "recovered_completion", first.OperationID, seam.OutcomeCompleted, 2))
	checkEffective(t, f, task, "recovered")
	task.Attempts[1].State = "running"
	checkEffective(t, f, task, "")
}
func TestQueryEffectiveSuccessorBeforeSourceClassRanking(t *testing.T) {
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	r := f.handoff(t)
	task := seam.DAGTaskSnapshot{CurrentAttemptID: "current", Attempts: []seam.DAGAttemptSnapshot{{AttemptID: "current", State: "completed", WorkOriginID: f.child.WorkOriginID,
		Results: []seam.DAGResultRef{resultRef("old-recovered", "recovered_completion", first.OperationID, seam.OutcomeCompleted, 999)}}}}
	// The committed handoff gap cannot expose the old completed result.
	checkEffective(t, f, task, "")
	next := f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
	f.finish(t, next, seam.OutcomeFailed, "")
	observed := f.capture(t, next)
	task.Attempts[0].Results = append(task.Attempts[0].Results, seam.DAGResultRef{ResultID: observed.ResultID, ReceiptID: observed.ReceiptID, Sequence: observed.ResultSequence, Source: observed.Source, Outcome: observed.Outcome})
	task.Attempts[0].State = "failed"
	checkEffective(t, f, task, observed.ResultID)
	task.Attempts[0].State = "completed"
	checkEffective(t, f, task, "")
}
func TestQueryEffectiveCurrentAdmissionPlan(t *testing.T) {
	f := newChainFixture(t)
	ctx := context.Background()
	tx, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"old-plan", "current-plan"} {
		if _, err = tx.Exec(ctx, `INSERT INTO work_dispatch_decisions(decision_id,receipt_id,work_origin_id,command_id,request_digest,request_json,observation_json,outcome,created_at) VALUES(?,?,?,?,?,'{}','{}','held','2026-10-18T00:00:00Z')`, name, name+"-receipt", f.child.WorkOriginID, name, name); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO work_execution_plans(command_id,work_origin_id,sequence,command_json,request_digest,created_at) VALUES(?,?,?,'{}',?,'2026-10-18T00:00:00Z')`, name, f.child.WorkOriginID, i+1, name); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	old := resultRef("old-decision", "admission_decision", "", seam.OutcomeHeld, 900)
	old.Source.DecisionCommandID = "old-plan"
	current := resultRef("current-decision", "admission_decision", "", seam.OutcomeHeld, 1)
	current.Source.DecisionCommandID = "current-plan"
	task := seam.DAGTaskSnapshot{CurrentAttemptID: "current", Attempts: []seam.DAGAttemptSnapshot{{AttemptID: "current", State: "held", WorkOriginID: f.child.WorkOriginID, Results: []seam.DAGResultRef{current, old}}}}
	checkEffective(t, f, task, current.ResultID)
}
