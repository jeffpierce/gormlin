package dag

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type runAdmission struct {
	Parent seam.ConversationCoordinate
}

type taskAdmissionPlan struct {
	Command          seam.ChildCreateCommand
	Ordinal          int
	Dependencies     []seam.DAGDependencyRef
	ParentBinding    *seam.WorkBindingIntent
	ParentRouteModel *seam.RouteModelCoordinate
	PoolEffort       string   // the chosen member's effort, used when the task names none
	PoolNotes        []string // fallback activations, written to the run log once admitted
	Level            *int     // the level a pool attempt was chosen at
	PoolAccount      string
	PoolModel        string
	Escalation       *pendingEscalation // the reviewer order this attempt carries out
	InputContext     []attemptInputContext
}

// copyRun returns a private copy of a run for work that must call the
// conversation store, which may not run under the registry mutex.
func (s *Store) copyRun(id seam.OpaqueID) (*runDoc, error) {
	var c *runDoc
	err := s.read(id, func(r *runDoc) error {
		var err error
		c, err = cloneRun(r)
		return err
	})
	return c, err
}

// planTaskAdmission works out what admitting the task would do now, from a
// private copy of the run. It writes nothing. retry skips the first-attempt
// readiness checks.
func (s *Store) planTaskAdmission(ctx context.Context, producer *conversation.WorkProducer, run *runDoc, taskID seam.OpaqueID, retry bool) (taskAdmissionPlan, error) {
	var plan taskAdmissionPlan
	if run.StopRequested && runReopenFrom(ctx) == nil {
		return plan, held("run_stop_requested", "This run was stopped, so it starts nothing by itself. Retry one of its tasks to reopen it.")
	}
	current, err := s.conversations.ReadConversationCoordinate(ctx, run.Parent.ConversationID)
	if err != nil {
		return plan, err
	}
	if current.StandingAgentID != run.Parent.StandingAgentID {
		// Kept: a child started now would run as a different standing agent than the one
		// that owns this run (its account, routes and rules), and the conversation layer
		// refuses that exact mismatch too. The coordinate of the parent is not compared
		// here; only who the parent is.
		s.admissionLogger(ctx).Warn("DAG admission refused: the parent conversation belongs to a different agent than the run", "module", "dag", "run_id", run.RunID, "task_id", taskID,
			"parent_conversation_id", run.Parent.ConversationID, "run_standing_agent_id", run.Parent.StandingAgentID, "current_standing_agent_id", current.StandingAgentID,
			"cause", "parent_standing_changed", "effect", "the task is not started; no child was created")
		return plan, held("parent_standing_changed", "This run belongs to a different agent than the one now in its conversation, so its tasks were not started.")
	}
	parent := current
	task := run.task(taskID)
	if task == nil {
		return plan, invalid("task_missing", "The DAG task does not exist.")
	}
	if retry && task.MergeConflict != nil {
		return plan, held("merge_conflict_owner_required", "The owning orchestrator handles this merge hold. If it has already resolved the hold, normal admission will continue.")
	}
	queued := queuedExecutionFrom(ctx)
	if queued != nil {
		if _, err := s.checkQueuedExecutionSource(queued, run); err != nil {
			return plan, err
		}
	} else if task.QueuedRetry != nil {
		return plan, held("retry_already_queued", "This task has a queued public Retry.")
	}
	if !retry {
		if task.Current != "" {
			return plan, held("active_attempt", "DAG task already has an attempt")
		}
		if task.State != "ready" && task.State != "held" {
			return plan, held("not_ready", "DAG task is not dependency-ready")
		}
		if task.State == "held" && len(task.Attempts) > 0 {
			return plan, held("attempt_held", "The DAG task has an existing held attempt")
		}
	}
	plan.Ordinal = len(task.Attempts) + 1
	plan.Escalation = task.Pending
	if plan.Ordinal-autoRetriedAttempts(task) > maxAttempts { // attempts the host started after a transient provider failure are bounded by their own wait budget
		return plan, held("attempt_bound", "DAG task attempt limit reached")
	}
	plan.Dependencies, err = s.dependencyInputs(ctx, producer, run, task)
	if err != nil {
		return plan, err
	}
	if tip, tipErr := s.reviewRetryPreviousTip(ctx, run, task); tipErr == nil && tip != "" && len(task.Spec.DependsOn) > 0 {
		text := "Previous attempt's committed tip (for continuity): " + tip + ". The selected worktree start is recorded on this attempt."
		plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "previous_attempt_tip", Bytes: len(text), Text: text})
		// The note is appended below after dependency content has been assembled.
	}
	binding, routeModel := task.Binding.Binding, task.Binding.RouteModel
	snapshot, err := s.configuration.Read(ctx)
	if err != nil {
		return plan, err
	}
	currentRevision := snapshot.Revision
	if routeModel != nil && routeModel.IsPool() {
		minLevel := 0
		if task.Pending != nil {
			minLevel = task.Pending.MinLevel
		}
		choice, poolErr := s.resolveTaskPool(ctx, run, task, snapshot, minLevel)
		if poolErr != nil {
			return plan, poolErr
		}
		plan.PoolEffort, plan.PoolNotes, plan.Level, plan.PoolAccount, plan.PoolModel = choice.Effort, choice.Notes, &choice.Level, choice.Account, choice.Model
		routeModel = &choice.Member
	}
	if routeModel != nil {
		selected, selectErr := currentDAGRouteChoice(*routeModel, snapshot)
		if selectErr != nil {
			return plan, selectErr
		}
		routeModel = &selected
		if plan.Escalation != nil && plan.Level == nil {
			plan.PoolAccount, plan.PoolModel = string(selected.AccountID), selected.VendorModelID
		}
		if err = s.configuration.ValidateWorkRouteModel(ctx, currentRevision, *routeModel); err != nil {
			return plan, err
		}
	} else if err = s.configuration.ValidateWorkBinding(ctx, currentRevision, binding); err != nil {
		return plan, err
	}
	if run.ParentBinding.RouteModel != nil {
		selected, selectErr := currentDAGRouteChoice(*run.ParentBinding.RouteModel, snapshot)
		if selectErr != nil {
			return plan, selectErr
		}
		if err = s.configuration.ValidateWorkRouteModel(ctx, currentRevision, selected); err != nil {
			return plan, err
		}
		plan.ParentRouteModel = &selected
	} else {
		pb := run.ParentBinding.Binding
		if err = s.configuration.ValidateWorkBinding(ctx, currentRevision, pb); err != nil {
			return plan, err
		}
		plan.ParentBinding = &pb
	}
	input, err := s.dependencyContent(ctx, producer, run, taskID, task.Spec.Instructions, plan.Dependencies)
	if err != nil {
		return plan, err
	}
	for _, context := range plan.InputContext {
		if context.Kind == "previous_attempt_tip" {
			input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: context.Text})
		}
	}
	if p := task.Pending; p != nil {
		text := rejectionNote(p)
		input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
		plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "reviewer_reasons", Bytes: len(text), Text: text})
		if ruling := rulingInput(p); ruling != "" {
			input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: ruling})
			plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "orchestrator_ruling", Bytes: len(ruling), Text: ruling})
		}
	}
	if queued != nil && !queued.queued.ReviewerRerun && queued.queued.By.Reason != "" {
		text := fmt.Sprintf("Orchestrator ruling on this retry (ruled by %s at %s):\n%s",
			rulerLabel(queued.queued.By.Actor), queued.queued.QueuedAt, queued.queued.By.Reason)
		input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
		plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "orchestrator_retry_ruling", Bytes: len(text), Text: text})
	}
	if note := task.PendingNote; note != nil {
		text := "Orchestrator note (added by " + rulerLabel(note.Actor) + " at " + note.CreatedAt + "):\n" + note.Text
		input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
		plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "orchestrator_note", Bytes: len(text), Text: text})
	}
	if context := task.ReviewContext; context != nil {
		text := "Prior verdict for this re-review: " + context.Decision + "\nReviewer reasons:\n" + context.Reasons
		if context.Decision == "" {
			text = "The previous reviewer attempt produced no verdict."
		}
		if context.Ruling != "" {
			text += fmt.Sprintf("\n\nOrchestrator ruling on the previous review (ruled by %s at %s):\n%s", context.Actor, context.RuledAt, context.Ruling)
		}
		input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
		plan.InputContext = append(plan.InputContext, attemptInputContext{Kind: "prior_verdict", Bytes: len(text), Text: text})
	}
	plan.Command = seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: producerRevision,
		Source: parent, Destination: parent, ChildStandingAgentID: task.Spec.StandingAgentID,
		Binding: binding, RouteModel: routeModel, ExpectedConfigRevision: currentRevision,
		Title: task.Spec.Title, Effort: plan.taskEffort(task.Spec.Effort), Input: input, OriginalAttachment: nil,
		Upstream: &seam.UpstreamWorkCoordinate{RunID: run.RunID, TaskID: taskID, AttemptID: seam.NewOpaqueID()}}
	if queued != nil {
		plan.Command.CommandID = queued.queued.ChildCommandID
		plan.Command.Upstream.AttemptID = queued.queued.AttemptID
	}
	return plan, nil
}
