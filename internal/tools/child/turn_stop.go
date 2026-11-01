package child

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func registerTurnChildStopper(cfg Config, execution tools.ExecutionContext, admission seam.ChildAdmission) error {
	return cfg.Messages.RegisterTurnChildStopper(execution.OperationID, admission.WorkOriginID,
		func(ctx context.Context, cause message.CancellationCause) (message.ChildStopDisposition, error) {
			return stopTurnChild(ctx, cfg, execution.OperationID, admission.WorkOriginID, cause)
		})
}

func stopTurnChild(ctx context.Context, cfg Config, parentOperationID, originID seam.OpaqueID, cause message.CancellationCause) (message.ChildStopDisposition, error) {
	if ctx == nil || cfg.Store == nil || cfg.Messages == nil || cfg.Lifetime == nil {
		return "", errors.New("child stop authority unavailable")
	}
	producer, identity, err := cfg.Store.OpenChildMessageProducer(ctx, cfg.Lifetime, parentOperationID, originID)
	if err != nil {
		return "", err
	}
	if identity.ResourceID != parentOperationID {
		return "", errors.New("child stop producer does not match its parent turn")
	}
	snapshot, err := cfg.Store.ReadWorkExecution(ctx, producer, originID)
	if err != nil {
		return "", err
	}
	if snapshot.Invocation != nil {
		return cancelTurnChildInvocation(ctx, cfg, snapshot.Invocation.Accepted.OperationID, cause)
	}
	if snapshot.Stop != nil || snapshot.Decision != nil {
		return message.ChildStopAlreadyTerminal, nil
	}
	return stopUnadmittedTurnChild(ctx, cfg, producer, parentOperationID, originID, snapshot, cause)
}

func stopUnadmittedTurnChild(ctx context.Context, cfg Config, producer *conversation.WorkProducer, parentOperationID, originID seam.OpaqueID, snapshot seam.WorkExecutionSnapshot, cause message.CancellationCause) (message.ChildStopDisposition, error) {
	key, _ := json.Marshal([]string{"gormlin.parent-turn-child-stop.v1", string(parentOperationID), string(originID)})
	sum := sha256.Sum256(key)
	stopped, err := cfg.Store.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{
		CommandID: seam.OpaqueID(hex.EncodeToString(sum[:])), ChildWorkOriginID: originID,
		ProducerRevision: snapshot.Enrollment.Command.ProducerRevision,
	})
	if err != nil {
		return "", err
	}
	switch stopped.Disposition {
	case "stopped":
		return message.ChildStopStopped, nil
	case "already_admitted":
		if stopped.Invocation == nil {
			return "", errors.New("admitted child has no invocation receipt")
		}
		return cancelTurnChildInvocation(ctx, cfg, stopped.Invocation.Accepted.OperationID, cause)
	default:
		return "", errors.New("child stop returned an unrecognized disposition")
	}
}

func cancelTurnChildInvocation(ctx context.Context, cfg Config, operationID seam.OpaqueID, cause message.CancellationCause) (message.ChildStopDisposition, error) {
	if operationID == "" {
		return "", errors.New("child invocation has no accepted operation identity")
	}
	outcome, err := cfg.Messages.CancelWithCause(ctx, operationID, cause)
	if err != nil {
		return "", err
	}
	switch outcome {
	case seam.CancelledBeforeStart:
		return message.ChildStopStopped, nil
	case seam.CancelEffectUnobserved:
		return message.ChildStopCancelRequested, nil
	case seam.CompletedBeforeCancel, seam.CancelNotFound:
		return message.ChildStopAlreadyTerminal, nil
	default:
		return "", errors.New("child cancellation returned an unrecognized outcome")
	}
}
