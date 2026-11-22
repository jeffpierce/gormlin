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
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	if err := tryTaskAdmission(ctx, &s.admit); err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer s.releaseAdmission(notices)
	return s.admitTaskLocked(ctx, producer, runID, taskID, retry)
}

// Caller owns s.admit, including source qualification for every retry path.
func (s *Store) admitTaskLocked(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, retry bool, proof ...seam.DAGTaskCommand) (seam.DAGAttemptSnapshot, error) {
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	plan, err := s.planTaskAdmission(ctx, producer, run, taskID, retry)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	plan, err = detachAdmissionPlan(plan)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	retainedPlan, err := detachAdmissionPlan(plan)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	var retainedNative *seam.DAGNativeAbandonRetryReceipt
	var retainedOrdinary *seam.DAGOrdinaryOrphanRetryReceipt
	if len(proof) > 0 {
		retainedNative, err = cloneNativeRetryReceipt(nativeRetryReceipt(proof[0]))
		if err != nil {
			return seam.DAGAttemptSnapshot{}, err
		}
		retainedOrdinary = ordinaryRetryReceipt(proof[0])
	}
	action, err := s.beginPreparedAdmission(ctx, runID, taskID, plan.Command.Upstream.AttemptID, plan.Command.CommandID)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	defer action.finish()
	wt, err := s.provisionWorktree(ctx, run, run.task(taskID), plan.Ordinal, action)
	if err != nil {
		if priorRunWriteUnconfirmed(err) {
			action.beginReservation()
		}
		return seam.DAGAttemptSnapshot{}, err
	}
	if err = s.parentAtUse(ctx, run, taskID, &plan); err != nil {
		s.discardWorktree(ctx, run, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	retainedPlan.Command.Source, retainedPlan.Command.Destination = plan.Command.Source, plan.Command.Destination
	prepared, err := s.conversations.PrepareChildAdmission(ctx, plan.Command)
	if err != nil {
		s.childRefused(ctx, run, taskID, plan, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	attemptID := plan.Command.Upstream.AttemptID
	expected := run.task(taskID).Current
	var retainedWorktree *worktreeDoc
	if wt != nil {
		value := *wt
		retainedWorktree = &value
	}
	// Reserve the attempt and worktree before child creation. A failed or
	// uncertain child/owner write can never return this task to automatic retry.
	action.beginReservation()
	err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if t == nil || t.Current != expected || (!retry && t.State != "ready" && t.State != "held") {
			return held("active_attempt", "The DAG task changed before admission.")
		}
		if err := reopenAtAdmission(ctx, r, taskID); err != nil {
			return err
		}
		added := retainedAdmissionAttempt(attemptID, retainedPlan, retainedWorktree)
		if len(proof) > 0 {
			command := proof[0]
			added.NativeRetry, added.OrdinaryRetry = retainedNative, retainedOrdinary
			r.appendLog("retry_source_retained", string(taskID), string(attemptID), string(command.ExpectedAttemptID), "")
			if command.Action == seam.DAGActionRetryAt {
				added.Operator = ruling(command, commandRuler(command), "reviewer run again")
			}
		}
		t.Attempts = append(t.Attempts, added)
		recordEscalation(r, t, added, retainedPlan)
		t.Current, t.State, t.Reason = attemptID, "pending", "admission_incomplete"
		r.State = "running"
		r.touch()
		r.appendLog("attempt_reserved", string(taskID), string(attemptID), "", "")
		for _, note := range plan.PoolNotes {
			r.appendLog("pool_fallback", string(taskID), string(attemptID), note, "")
		}
		return nil
	})
	if err != nil {
		if disposition, ok := err.(*runWriteDispositionError); ok && disposition.RunID == runID && !disposition.AttemptedHere && !priorRunWriteUnconfirmed(disposition.Cause) {
			action.noReservation()
		}
		s.failedReservationWorktree(ctx, run, taskID, attemptID, wt, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	owner := conversation.ChildAdmissionOwner{
		Workspace: taskWorkspace(run, wt), AgentFailureSelection: &action.selection,
		Retain: func(child seam.ChildAdmission) error {
			return s.retainAdmittedChild(ctx, runID, taskID, attemptID, child)
		},
		Activate: func(publish func() error) error {
			if err := lockAdmission(ctx, &s.activation); err != nil {
				return err
			}
			defer s.activation.Unlock()
			if err := s.admissionRead(ctx, runID, func(r *runDoc) error {
				t, a := r.attempt(attemptID)
				if r.StopRequested || t == nil || t.Current != attemptID || a.CancelRequested {
					return held("admission_stopped", "The retained child was stopped before executable enrollment.")
				}
				return nil
			}); err != nil {
				return err
			}
			return publish()
		},
	}
	action.enter()
	child, err := s.conversations.AdmitOwnedSelectionPreparedChild(ctx, producer, prepared, plan.ParentBinding, plan.ParentRouteModel, owner)
	action.returnedFromChild(err)
	if err != nil {
		// Once a child identity exists the worktree is retained too. Recovery uses
		// this exact assignment and cancels it; it never blindly creates a sibling.
		s.admissionLogger(ctx).Error("DAG child admission incomplete", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "work_origin_id", child.WorkOriginID, "cause", diagnosticCause(err), "effect", "retained assignment awaits exact cancellation; no fresh admission")
		return seam.DAGAttemptSnapshot{}, err
	}
	stamp := now()
	if err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		if a == nil {
			return invalid("attempt_missing", "The admitted attempt is missing.")
		}
		a.AdmissionPending = nil
		a.Reason = ""
		a.AdmittedAt = stamp
		if t := r.task(taskID); t != nil && t.Reason == "admission_incomplete" {
			t.Reason = ""
		}
		r.appendLog("attempt_admitted", string(taskID), string(attemptID), "", "")
		r.touch()
		return nil
	}); err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	action.handoffComplete()
	s.armDispatchStall(runID, attemptID, parseTime(stamp))
	s.admissionLogger(ctx).Info("DAG attempt admitted", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "ordinal", plan.Ordinal, "retry", retry, "config_revision", plan.Command.ExpectedConfigRevision)
	return seam.DAGAttemptSnapshot{AttemptID: attemptID, Ordinal: plan.Ordinal, State: "pending", WorkOriginID: child.WorkOriginID,
		Child: child.Child, ChildReceiptID: child.ReceiptID, ConfigRevision: plan.Command.ExpectedConfigRevision, OperationID: "",
		CreatedAt: child.CreatedAt, Dependencies: append([]seam.DAGDependencyRef(nil), plan.Dependencies...)}, nil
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
