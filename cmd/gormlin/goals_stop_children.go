package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalChildStopper(lifetime context.Context, store *conversation.Store, messages goalruntime.Canceler, runtime *goalruntime.Runtime) func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error {
	if runtime != nil {
		runtime.SetStopEffectsContextFactory(goalStopEffectsContextFactory(lifetime))
	}
	return func(ctx context.Context, goal seam.OpaqueID, children []seam.GoalChildOriginReference) error {
		var failures error
		for _, child := range children {
			if child.State != "outstanding" {
				continue
			}
			origin, parent := child.WorkOriginID, child.ParentOperationID
			if origin == "" || parent == "" {
				failures = errors.Join(failures, fmt.Errorf("goal child origin lacks exact retained parent operation: %s", origin))
				continue
			}
			producer, identity, err := store.OpenChildMessageProducer(ctx, lifetime, parent, origin)
			if err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			if identity.ResourceID != parent {
				failures = errors.Join(failures, fmt.Errorf("goal child producer identity changed for parent operation %s", parent))
				continue
			}
			key, _ := json.Marshal([]string{"goal-child-stop-v1", string(goal), string(origin)})
			sum := sha256.Sum256(key)
			stopped, stopErr := store.StopChildWorkForOrigin(ctx, producer, seam.OpaqueID(hex.EncodeToString(sum[:])), origin)
			if stopErr != nil {
				failures = errors.Join(failures, stopErr, recordGoalChildStopUncertainty(ctx, runtime, goal, origin, stopErr))
				continue
			}
			switch stopped.Disposition {
			case "stop_requested":
				// Admission owns the accepted stop request and will report its outcome.
				continue
			case "stopped":
				if stopped.Stop == nil || stopped.Stop.StopID == "" || stopped.Stop.OperationID == "" || stopped.Stop.ReceiptID == "" || stopped.Stop.Command.ChildWorkOriginID != origin || runtime == nil {
					failures = errors.Join(failures, fmt.Errorf("goal child %s has no qualified stop receipt or outcome observer", origin))
					continue
				}
				failures = errors.Join(failures, runtime.RecordGoalChildOriginOutcome(ctx, goal, origin, "canceled", time.Now().UTC()))
			case "already_finished":
				if stopped.Invocation == nil || stopped.Invocation.WorkOriginID != origin || !observedGoalChildTerminal(stopped.Invocation) {
					failures = errors.Join(failures, fmt.Errorf("goal child %s lacks its observed terminal invocation", origin))
				}
			case "cancel_requested":
				if stopped.Invocation == nil || stopped.WorkStop == nil || stopped.WorkStop.StopID == "" || stopped.WorkStop.CommandID == "" || stopped.Invocation.WorkOriginID != origin || stopped.WorkStop.WorkOriginID != origin || stopped.WorkStop.LatestOperationID != stopped.Invocation.Accepted.OperationID || stopped.WorkStop.InvocationSequence != stopped.Invocation.Sequence {
					failures = errors.Join(failures, fmt.Errorf("goal child %s has no matching latest-operation stop receipt", origin))
					continue
				}
				failures = errors.Join(failures, cancelGoalChild(ctx, goal, stopped.Invocation.Accepted.OperationID, messages, runtime))
			default:
				failures = errors.Join(failures, fmt.Errorf("goal child %s stop returned %q", origin, stopped.Disposition))
			}
		}
		return failures
	}
}

func recordGoalChildStopUncertainty(ctx context.Context, runtime *goalruntime.Runtime, goal, origin seam.OpaqueID, stopErr error) error {
	var unsettled *seam.WorkAdmissionUnsettledError
	if !errors.As(stopErr, &unsettled) || unsettled.OperationID == "" {
		return nil
	}
	if runtime == nil {
		return fmt.Errorf("goal child %s has no cancellation observer for its unsettled operation", origin)
	}
	return runtime.RecordGoalCancellation(ctx, seam.GoalCancellationObservation{
		GoalID: goal, OperationID: unsettled.OperationID, State: "dispatch_pending",
		Cause: "A child was still being started when Stop arrived; it may still start. Check the child jobs and stop it there if it did.", ObservedAt: time.Now().UTC(),
	})
}

func observedGoalChildTerminal(inv *seam.WorkInvocation) bool {
	if inv == nil || inv.Accepted.OperationID == "" || inv.Result == nil || inv.Result.OperationID != inv.Accepted.OperationID {
		return false
	}
	switch inv.Result.Outcome {
	case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeInterrupted:
		return true
	default:
		return false
	}
}

func cancelGoalChild(ctx context.Context, goal, op seam.OpaqueID, messages goalruntime.Canceler, runtime *goalruntime.Runtime) error {
	if op == "" {
		return fmt.Errorf("goal child has no accepted operation identity")
	}
	if messages == nil {
		return fmt.Errorf("goal child cancellation authority is unavailable")
	}
	outcome, cancelErr := messages.Cancel(seam.WithCancelActor(ctx, "goal:"+string(goal), "goal.stop"), op)
	obs := seam.GoalCancellationObservation{GoalID: goal, OperationID: op, State: string(outcome), ObservedAt: time.Now().UTC()}
	if cancelErr != nil {
		obs.State = "dispatch_pending"
		obs.Cause = cancelErr.Error()
	} else if outcome == seam.CancelNotFound {
		obs.State = "dispatch_pending"
		slog.Warn("goal conversation child stop handling incomplete", "module", "goals", "receipt", true,
			"goal_id", goal, "operation_id", op, "cause", "message_cancel_not_found", "outcome", "dispatch_pending",
			"effect", "cancellation outcome remains pending")
	}
	if runtime == nil {
		return errors.Join(cancelErr, fmt.Errorf("goal child cancellation observer is unavailable"))
	}
	return errors.Join(cancelErr, runtime.RecordGoalCancellation(ctx, obs))
}
