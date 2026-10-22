package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalChildStopper(lifetime context.Context, store *conversation.Store, messages *message.Authority, runtime *goalruntime.Runtime) func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error {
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
			snapshot, err := store.ReadWorkExecution(ctx, producer, origin)
			if err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			if snapshot.Invocation != nil {
				failures = errors.Join(failures, cancelGoalChild(ctx, goal, snapshot.Invocation.Accepted.OperationID, messages, runtime))
				continue
			}
			key, _ := json.Marshal([]string{"goal-child-stop-v1", string(goal), string(origin)})
			sum := sha256.Sum256(key)
			stopped, stopErr := store.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: seam.OpaqueID(hex.EncodeToString(sum[:])), ChildWorkOriginID: origin, ProducerRevision: snapshot.Enrollment.Command.ProducerRevision})
			if stopErr != nil {
				failures = errors.Join(failures, stopErr)
				continue
			}
			switch stopped.Disposition {
			case "stopped":
				failures = errors.Join(failures, runtime.RecordGoalChildOriginOutcome(ctx, goal, origin, "canceled", time.Now().UTC()))
			case "already_admitted":
				if stopped.Invocation == nil {
					failures = errors.Join(failures, fmt.Errorf("goal child %s was admitted without an invocation receipt", origin))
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

func cancelGoalChild(ctx context.Context, goal, op seam.OpaqueID, messages *message.Authority, runtime *goalruntime.Runtime) error {
	if op == "" {
		return fmt.Errorf("goal child has no accepted operation identity")
	}
	if messages == nil {
		return fmt.Errorf("goal child cancellation authority is unavailable")
	}
	outcome, cancelErr := messages.Cancel(ctx, op)
	obs := seam.GoalCancellationObservation{GoalID: goal, OperationID: op, State: string(outcome), ObservedAt: time.Now().UTC()}
	if cancelErr != nil {
		obs.Cause = cancelErr.Error()
	}
	if runtime == nil {
		return errors.Join(cancelErr, fmt.Errorf("goal child cancellation observer is unavailable"))
	}
	return errors.Join(cancelErr, runtime.RecordGoalCancellation(ctx, obs))
}
