package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryGrant is what qualifying a retry decided: who asked, whether that
// caller may reopen a stopped run or start an interrupted task again, the
// direct kind when no further source proof was needed, and the reopen
// authority for a stopped run.
type retryGrant struct {
	by      ruler
	allowed bool
	direct  string
	reopen  *runReopen
}

func (s *Store) qualifyRetry(ctx context.Context, p *conversation.WorkProducer, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID) (retryGrant, error) {
	var g retryGrant
	var err error
	if g.by, g.allowed, err = s.retryRuler(ctx, run, cmd); err != nil {
		return g, err
	}
	if run.StopRequested {
		if !g.allowed {
			return g, held("run_stop_requested", "This run was stopped. Only the agent that started it, from its own conversation, or the person in Board or Jobs can retry its tasks, which reopens the run.")
		}
		if g.reopen, err = newRunReopen(run, cmd.TaskID, g.by); err != nil {
			return g, err
		}
	}
	_, prior := run.attempt(cmd.ExpectedAttemptID)
	if prior != nil && prior.AdmissionAborted && prior.WorkOriginID == "" && prior.State == "cancelled" {
		if descendantAttempts(run, cmd.TaskID) {
			return g, held("retry_descendant", "A descendant attempt already accepted this predecessor")
		}
		return g, nil // Retained reservation proves no executable child was published.
	}
	observation, err := s.effectiveAttempt(ctx, p, run, cmd.TaskID, cmd.ExpectedAttemptID)
	if err != nil {
		return g, err
	}
	if !nativeRetryFields(cmd) && !ordinaryRetryFields(cmd) && observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled {
		if g.direct = directRetryKind(run.task(cmd.TaskID), observation); g.direct != "" {
			return g, s.qualifyDirectRetry(ctx, run, cmd, origin, g)
		}
	}
	return g, s.qualifySourceRetry(ctx, run, cmd, origin, observation)
}

// qualifySourceRetry is the retry that needs a source-backed outcome: a failed
// or cancelled result, or an uncertain one released locally with its receipt.
func (s *Store) qualifySourceRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID, observation seam.ChildResultObservation) error {
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled &&
		observation.Source.Kind != "native_local_abandon" && observation.Source.Kind != "ordinary_local_abandon" {
		return held("retry_source", "Retry requires a current source-backed failed or cancelled outcome")
	}
	if retainedTerminalRetrySource(observation.Source.Kind) && (observation.Outcome == seam.OutcomeFailed || observation.Outcome == seam.OutcomeCancelled) {
		leftBehind, presenceErr := s.invocationsLeftBehind(origin)
		if presenceErr != nil {
			return presenceErr
		}
		if leftBehind {
			if descendantAttempts(run, cmd.TaskID) {
				return held("retry_descendant", "A descendant attempt already accepted this predecessor")
			}
			return nil // Exact retained result was requalified above; old dispatch is process-only.
		}
	}
	invocation, err := retrySelectedInvocation(ctx, s.conversations, origin, observation)
	if err != nil {
		return err
	}
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled {
		if observation.Source.Kind == "native_local_abandon" {
			if err = s.qualifyNativeRetry(ctx, run, cmd, string(origin), observation, invocation); err != nil {
				return err
			}
		} else if err = s.qualifyOrdinaryRetry(ctx, run, cmd, string(origin), observation, invocation); err != nil {
			return err
		}
	} else {
		if err = s.retryInvocationSettled(ctx, observation, invocation); err != nil {
			return err
		}
	}
	// Transient admission refusals remain owned by the enrolled executor.
	if observation.Source.Kind == "admission_decision" && observation.Error != nil {
		switch observation.Error.Code {
		case seam.CodeGenerationStale, seam.CodeConfigStale, seam.CodeConversationBusy:
			return held("retry_rebasable", "This admission is still being reconciled. Wait for its outcome or cancel the attempt first.")
		}
	}
	if descendantAttempts(run, cmd.TaskID) {
		return held("retry_descendant", "A descendant attempt already accepted this predecessor")
	}
	return nil
}

// descendantAttempts reports whether any task downstream of root has an attempt.
func descendantAttempts(run *runDoc, root seam.OpaqueID) bool {
	seen := map[seam.OpaqueID]bool{}
	queue := []seam.OpaqueID{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range run.Edges {
			if e.Parent != cur || seen[e.Child] {
				continue
			}
			seen[e.Child] = true
			if t := run.task(e.Child); t != nil && len(t.Attempts) > 0 {
				return true
			}
			queue = append(queue, e.Child)
		}
	}
	return false
}

func retainedTerminalRetrySource(kind string) bool {
	switch kind {
	case "provider_result", "recovered_completion", "recovery_retirement", "operator_work_stop":
		return true
	}
	return false
}
