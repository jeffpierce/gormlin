package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CommandJobLookup reads one command job by its job id alone; found is false
// when no command job has that id.
type CommandJobLookup func(context.Context, seam.OpaqueID) (seam.JobRecord, bool, error)

// jobTagDeps are the job owners a goal tag reads and writes: the command job
// store, the Jobs run store (from SetGoalDAGRunReader), and the command job
// terminal observer, for a job that ends while it is being tagged.
type jobTagDeps struct {
	commands CommandJobLookup
	runs     seam.GoalRunTagger
	ended    func(seam.JobRecord)
}

// SetCommandJobTagging connects the command job side of goal tags.
func (r *Runtime) SetCommandJobTagging(lookup CommandJobLookup, ended func(seam.JobRecord)) {
	if r != nil {
		r.tag.commands, r.tag.ended = lookup, ended
	}
}

const (
	tagEffectAdded   = "the goal waits for this job and continues on its result; stopping the goal cancels it"
	tagEffectAlready = "the job already was this goal's work; nothing changed"
)

// TagGoalJob adds a running command job or Jobs run to an active goal. Each
// kind keeps the one association it already has for work the goal started
// itself: a command job becomes a child record in the goal file, a Jobs run
// gets the goal stamped on its run file. Everything else (the waiting count at
// the boundary, the wake on its end, Stop, the goal's job list) is derived from
// that one fact. A refusal states its cause and is an INFO receipt.
func (r *Runtime) TagGoalJob(ctx context.Context, tag seam.GoalJobTag) (seam.GoalJobTagReceipt, error) {
	receipt := seam.GoalJobTagReceipt{GoalID: tag.GoalID, JobID: tag.JobID}
	if r == nil || r.store == nil || tag.GoalID == "" || tag.JobID == "" || tag.PrincipalID == "" || tag.StandingAgentID == "" || tag.OperationID == "" {
		return receipt, fmt.Errorf("goal tag lacks the exact goal, job and accepted caller")
	}
	receipt, err := r.tagGoalJob(ctx, tag, receipt)
	log := slog.Default()
	attrs := []any{"module", "goals", "goal_id", tag.GoalID, "goal_revision", receipt.GoalRevision, "observed_goal_revision", tag.ObservedRevision,
		"job_id", tag.JobID, "job_kind", receipt.JobKind, "job_attempt_id", receipt.JobAttemptID, "operation_id", tag.OperationID, "tool_call_id", tag.ToolCallID, "actor", tagActor(tag)}
	var typed seam.TypedError
	switch {
	case err == nil:
		log.Info("goal job tagged", append(attrs, "receipt", true, "outcome", receipt.Outcome, "effect", receipt.Effect)...)
	case isUnconfirmedDAGTag(err):
		cause, _ := diag.RedactText(err.Error())
		if len([]rune(cause)) > 1024 {
			cause = string([]rune(cause)[:1024])
		}
		log.Warn("goal job tag outcome unconfirmed", append(attrs, "cause", cause, "effect", "the saved association may or may not have changed; verify it before another tag")...)
		err = &goalTagUnconfirmedError{cause: err}
	case errors.As(err, &typed):
		log.Info("goal job tag refused", append(attrs, "receipt", true, "refusal", true, "cause", err.Error(), "effect", "the job was not added; the refusal went back to the caller")...)
	default:
		log.Warn("goal job tag failed", append(attrs, "cause", err.Error(), "effect", "the saved association could not be confirmed")...)
	}
	return receipt, err
}

// An earlier unconfirmed run write also uses this type; do not claim this
// invocation entered the writer, or that the association was absent.
func isUnconfirmedDAGTag(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeDAGHeld && typed.UnderlyingCause.Source == "internal/dag" && typed.UnderlyingCause.Type == "run_write_unconfirmed"
}

type goalTagUnconfirmedError struct{ cause error }

func (e *goalTagUnconfirmedError) safe() seam.TypedError {
	return seam.TypedError{Code: seam.CodeGoalTagUnconfirmed, Phase: seam.PhaseCommit, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The saved goal association could not be confirmed. Check the job and goal before trying another tag.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/goalruntime", Type: "goal_tag_unconfirmed"}}
}

func (e *goalTagUnconfirmedError) Error() string   { return e.safe().Message }
func (e *goalTagUnconfirmedError) Unwrap() []error { return []error{e.safe(), e.cause} }

func (r *Runtime) tagGoalJob(ctx context.Context, tag seam.GoalJobTag, receipt seam.GoalJobTagReceipt) (seam.GoalJobTagReceipt, error) {
	page, err := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: tag.GoalID, PrincipalID: tag.PrincipalID, StandingAgentID: tag.StandingAgentID,
		Projection: seam.GoalReadCurrent, Limit: 1})
	if err != nil {
		return receipt, err
	}
	if len(page.Goals) != 1 {
		return receipt, tagRefusal("goal %s is not one of this agent's goals", tag.GoalID)
	}
	goal := page.Goals[0]
	receipt.GoalRevision = goal.Revision
	if goal.State != seam.GoalActive {
		return receipt, tagRefusal("goal %s is %s; a job can be added only to an active goal, so resume it first", tag.GoalID, goal.State)
	}
	if r.tag.commands != nil {
		job, found, err := r.tag.commands(ctx, tag.JobID)
		if err != nil {
			return receipt, err
		}
		if found && job.Producer.PrincipalID == tag.PrincipalID {
			return r.tagCommandJob(ctx, tag, job, receipt)
		}
	}
	if r.tag.runs != nil {
		result, err := r.tag.runs.TagRunToGoal(ctx, seam.GoalRunTag{RunID: tag.JobID, GoalID: tag.GoalID, GoalRevision: goal.Revision,
			PrincipalID: tag.PrincipalID, OperationID: tag.OperationID})
		if result.Found || err != nil {
			receipt.JobKind = seam.GoalJobKindDAG
		}
		if err != nil || !result.Found {
			if err == nil {
				err = tagRefusal("no command job or Jobs run with id %s is visible to this agent; tag takes the job_id of a running command job or the run_id of a running Jobs run", tag.JobID)
			}
			return receipt, err
		}
		receipt.Outcome, receipt.Effect = tagOutcome(result.Added)
		return receipt, nil
	}
	return receipt, tagRefusal("no command job with id %s is visible to this agent, and Jobs runs are not available to tag", tag.JobID)
}

func (r *Runtime) tagCommandJob(ctx context.Context, tag seam.GoalJobTag, job seam.JobRecord, receipt seam.GoalJobTagReceipt) (seam.GoalJobTagReceipt, error) {
	receipt.JobKind, receipt.JobAttemptID = seam.GoalJobKindCommand, job.JobAttemptID
	if job.State == seam.JobTerminal {
		ended := string(job.Outcome)
		if job.ReasonCode != "" {
			ended += ", " + job.ReasonCode
		}
		return receipt, tagRefusal("command job %s already finished (%s); only a running job can be added to a goal", job.JobID, ended)
	}
	revision, added, err := r.store.TagGoalChildJob(ctx, tag.GoalID, job.JobTarget, tag.OperationID)
	if err != nil {
		return receipt, err
	}
	receipt.GoalRevision = revision
	receipt.Outcome, receipt.Effect = tagOutcome(added)
	if added {
		r.observeIfEnded(job.JobID)
	}
	return receipt, nil
}

// observeIfEnded hands a just-tagged job to the terminal observer when it ended
// between the read that found it running and the link: its own terminal
// observation then found no goal child to record its end on.
func (r *Runtime) observeIfEnded(id seam.OpaqueID) {
	if r.tag.ended == nil || r.tag.commands == nil {
		return
	}
	job, found, err := r.tag.commands(context.Background(), id)
	if err != nil || !found || job.State != seam.JobTerminal {
		return
	}
	slog.Default().Info("goal tagged job ended while it was tagged", "module", "goals", "job_id", id, "job_attempt_id", job.JobAttemptID,
		"outcome", job.Outcome, "effect", "its end is recorded on the goal now")
	r.tag.ended(job)
}

func tagOutcome(added bool) (string, string) {
	if added {
		return "tagged", tagEffectAdded
	}
	return "already_tagged", tagEffectAlready
}

func tagRefusal(format string, args ...any) error {
	return seam.TypedError{Code: seam.CodeJobConflict, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNotApplicable, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: fmt.Sprintf(format, args...)}
}

var _ seam.GoalJobTagger = (*Runtime)(nil)

// ActiveGoalChoices lists the principal's active goals for the operator's
// add-to-goal picker.
func (r *Runtime) ActiveGoalChoices(ctx context.Context, principal seam.OpaqueID) ([]seam.JobGoalChoice, error) {
	if r == nil || r.store == nil {
		return nil, fmt.Errorf("goal runtime is unavailable")
	}
	return r.store.ActiveGoalChoices(ctx, principal)
}

var _ seam.GoalChoiceLister = (*Runtime)(nil)

// tagActor names who asked for a tag: the operator from the Jobs surface, or
// the agent through its goal_tag tool.
func tagActor(tag seam.GoalJobTag) string {
	if tag.Actor == seam.GoalActorOperator {
		return "operator"
	}
	return "agent"
}
