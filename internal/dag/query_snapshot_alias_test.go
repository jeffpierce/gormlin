package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGSnapshotAndFeedbackDetachLiveValues(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	supported := true
	route := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool"}, ObservationProvenance: seam.RouteModelObservationUnavailable,
		Capabilities: &seam.ModelCapabilities{ToolCalling: &supported, InputModalities: []string{}, Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}}, Thinking: &seam.ModelThinkingCapability{Types: map[string]seam.ModelCapabilitySupport{}, Values: []seam.ModelThinkingValue{}}}}
	level := 2
	admission := &seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: "origin", Producer: seam.WorkProducerIdentity{PrincipalID: "principal"}, Child: seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent", HeadID: "head"}, Upstream: &seam.UpstreamWorkCoordinate{RunID: "run", TaskID: "task", AttemptID: "attempt"}, RouteModel: route}
	attempt := &attemptDoc{ID: "attempt", State: "running", WorkOriginID: "origin", ConfigRevision: 1, Admission: admission, Level: &level, Escalation: &seam.DAGEscalationReceipt{Reasons: "original"}, Operator: &seam.DAGOperatorReceipt{Reason: "original"}, Worktree: &worktreeDoc{Path: "path"}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: "workspace"}, ConfigRevision: seam.ConfigRevisionString("original")}, ParentBinding: dagSelection{RouteModel: route}, WorktreeBase: &gitworktree.Base{Repo: "repo"}, Tasks: []*taskDoc{{ID: "task", State: "running", Current: "attempt", Spec: seam.DAGTaskSpec{Key: "task", DependsOn: []string{"dependency"}, RouteModel: route}, Attempts: []*attemptDoc{attempt}}}}
	s := &Store{homes: h, log: slog.Default(), reg: registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}}
	var snap seam.DAGRunSnapshot
	if err = s.read("run", func(r *runDoc) error { var err error; snap, err = s.snapshotRun(context.Background(), r); return err }); err != nil {
		t.Fatal(err)
	}
	gotRoute := snap.ParentRouteModel
	if gotRoute == nil || gotRoute.Capabilities == nil || gotRoute.Capabilities.InputModalities == nil || gotRoute.Capabilities.Effort.Levels == nil || gotRoute.Capabilities.Thinking.Types == nil || gotRoute.Capabilities.Thinking.Values == nil {
		t.Fatal("empty capability shapes changed")
	}
	*gotRoute.Capabilities.ToolCalling = false
	gotRoute.Capabilities.Effort.Levels["new"] = seam.ModelCapabilitySupport{}
	snap.Workspace.Selection.Path = "changed"
	if err = snap.Workspace.ConfigRevision.UnmarshalJSON([]byte(`"changed"`)); err != nil {
		t.Fatal(err)
	}
	snap.Tasks[0].Spec.DependsOn[0] = "changed"
	snap.Tasks[0].Spec.RouteModel.PoolID = "changed"
	*snap.Tasks[0].Attempts[0].Level = 9
	snap.Tasks[0].Attempts[0].Escalation.Reasons = "changed"
	snap.Tasks[0].Attempts[0].Operator.Reason = "changed"
	_, _, feedback, err := s.WorktreeFeedbackSource(context.Background(), "run", "task", "attempt")
	if err != nil {
		t.Fatal(err)
	}
	*feedback.Capabilities.ToolCalling = false
	feedback.Capabilities.Thinking.Values = append(feedback.Capabilities.Thinking.Values, seam.ModelThinkingValue{Value: "changed"})
	if err = s.read("run", func(r *runDoc) error {
		if r.Workspace.Selection.Path != "workspace" || r.Workspace.ConfigRevision.String() != "original" || r.Tasks[0].Spec.DependsOn[0] != "dependency" || r.Tasks[0].Spec.RouteModel.PoolID != "pool" || !*r.ParentBinding.RouteModel.Capabilities.ToolCalling || len(r.ParentBinding.RouteModel.Capabilities.Effort.Levels) != 0 || len(r.Tasks[0].Attempts[0].Admission.RouteModel.Capabilities.Thinking.Values) != 0 || *r.Tasks[0].Attempts[0].Level != 2 || r.Tasks[0].Attempts[0].Escalation.Reasons != "original" || r.Tasks[0].Attempts[0].Operator.Reason != "original" {
			t.Fatal("snapshot or feedback mutated the live run")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
