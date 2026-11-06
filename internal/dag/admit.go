package dag

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type runAdmission struct {
	Parent seam.ConversationCoordinate
}

// admitTask admits one task's child and records the new attempt. One
// admission runs at a time, so the DAG state the plan computed is still true
// when the child is created. The parent conversation is not under that lock:
// its own turns advance its head at any moment, so its coordinate is read
// again at the point of use, after the worktree is provisioned. retry
// replaces the task's current attempt.
func (s *Store) admitTask(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, retry bool) (seam.DAGAttemptSnapshot, error) {
	s.admit.Lock()
	defer s.admit.Unlock()
	run, err := s.copyRun(runID)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	plan, err := s.planTaskAdmission(ctx, producer, run, taskID, retry)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	wt, err := s.provisionWorktree(ctx, run, run.task(taskID), plan.Ordinal)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	if err = s.parentAtUse(ctx, run, taskID, &plan); err != nil {
		s.discardWorktree(ctx, run, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	prepared, err := s.conversations.PrepareChildAdmission(ctx, plan.Command)
	if err != nil {
		s.childRefused(ctx, run, taskID, plan, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	child, err := s.conversations.AdmitExecutableSelectionPreparedChild(ctx, producer, prepared, plan.ParentBinding, plan.ParentRouteModel)
	if err != nil {
		s.childRefused(ctx, run, taskID, plan, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	workerPath := ""
	if wt != nil {
		workerPath = wt.Path
	}
	if err = s.inheritTaskWorkspace(ctx, producer, run, child.WorkOriginID, workerPath); err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	attemptID := plan.Command.Upstream.AttemptID
	err = s.mutate(runID, func(r *runDoc) error {
		t := r.task(taskID)
		if t == nil || (!retry && t.Current != "") {
			return held("active_attempt", "DAG task already has an attempt")
		}
		admission := child
		t.Attempts = append(t.Attempts, &attemptDoc{ID: attemptID, Ordinal: plan.Ordinal, State: "pending", WorkOriginID: child.WorkOriginID,
			Admission: &admission, ChildReceiptID: child.ReceiptID, ConfigRevision: plan.Command.ExpectedConfigRevision, CreatedAt: now(), Deps: plan.Dependencies, Worktree: wt})
		added := t.Attempts[len(t.Attempts)-1]
		added.Level = plan.Level
		recordEscalation(r, t, added, plan)
		t.Current, t.State, t.Reason = attemptID, "pending", ""
		r.State = "running"
		r.touch()
		r.appendLog("attempt_admitted", string(taskID), string(attemptID), "", "")
		for _, note := range plan.PoolNotes {
			r.appendLog("pool_fallback", string(taskID), string(attemptID), note, "")
		}
		return nil
	})
	if err != nil {
		s.log.Error("DAG attempt admitted but not recorded", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "work_origin_id", child.WorkOriginID, "error", err.Error(), "effect", "child exists without a run record")
		return seam.DAGAttemptSnapshot{}, err
	}
	s.log.Info("DAG attempt admitted", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "ordinal", plan.Ordinal, "retry", retry, "config_revision", plan.Command.ExpectedConfigRevision)
	return seam.DAGAttemptSnapshot{AttemptID: attemptID, Ordinal: plan.Ordinal, State: "pending", WorkOriginID: child.WorkOriginID,
		Child: child.Child, ChildReceiptID: child.ReceiptID, ConfigRevision: plan.Command.ExpectedConfigRevision, OperationID: "",
		CreatedAt: child.CreatedAt, Dependencies: plan.Dependencies}, nil
}

func (s *Store) dependencyInputs(ctx context.Context, p *conversation.WorkProducer, run *runDoc, task *taskDoc) ([]seam.DAGDependencyRef, error) {
	out := []seam.DAGDependencyRef{}
	parents := map[seam.OpaqueID]bool{}
	for _, e := range run.Edges {
		if e.Child != task.ID || parents[e.Parent] {
			continue
		}
		parents[e.Parent] = true
		pt := run.task(e.Parent)
		pa := run.currentAttempt(pt)
		if pa == nil || pa.State != "completed" {
			return nil, held("dependency_pending", "DAG dependencies are not all successfully settled")
		}
		best, err := s.effectiveAttempt(ctx, p, run, pt.ID, pa.ID)
		if err != nil {
			return nil, err
		}
		if best.ResultID == "" || best.Outcome != seam.OutcomeCompleted {
			return nil, held("dependency_outcome", "A dependency has no successful qualified result")
		}
		out = append(out, seam.DAGDependencyRef{TaskID: pt.ID, AttemptID: pa.ID, ResultID: best.ResultID, ReceiptID: best.ReceiptID})
	}
	sortDeps(out)
	return out, nil
}

func sortDeps(d []seam.DAGDependencyRef) {
	for i := 1; i < len(d); i++ {
		for j := i; j > 0 && d[j].TaskID < d[j-1].TaskID; j-- {
			d[j], d[j-1] = d[j-1], d[j]
		}
	}
}

func (s *Store) dependencyContent(ctx context.Context, producer *conversation.WorkProducer, run *runDoc, instructions string, deps []seam.DAGDependencyRef) (seam.Content, error) {
	type item struct {
		Ref      seam.DAGDependencyRef  `json:"ref"`
		TaskKey  string                 `json:"task_key"`
		Source   seam.ChildResultSource `json:"source"`
		Outcome  seam.Outcome           `json:"outcome"`
		Response *seam.Content          `json:"response,omitempty"`
	}
	items := make([]item, 0, len(deps))
	for _, dep := range deps {
		t := run.task(dep.TaskID)
		if t == nil {
			return seam.Content{}, invalid("dependency_task", "A dependency task does not exist.")
		}
		obs, err := s.conversations.ReadChildResult(ctx, producer, dep.ResultID)
		if err != nil {
			return seam.Content{}, err
		}
		items = append(items, item{Ref: dep, TaskKey: t.Key, Source: obs.Source, Outcome: obs.Outcome, Response: obs.Response})
	}
	if len(deps) == 0 {
		// No dependencies: an empty context block carries nothing and models echo it.
		return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: instructions}}}, nil
	}
	body := struct {
		Schema string `json:"schema"`
		Data   []item `json:"data"`
	}{"gormlin.dag.dependency-context.v1", items}
	b, err := json.Marshal(body)
	if err != nil {
		return seam.Content{}, err
	}
	if len(b)+len(instructions) > seam.MaxWorkCommandBytes {
		return seam.Content{}, held("dependency_bound", "Dependency context exceeds the child input bound")
	}
	return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: instructions}, {Type: seam.ContentBlockText, Text: string(b)}}}, nil
}
