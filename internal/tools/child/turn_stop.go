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
	return stopTurnChildByOrigin(ctx, cfg, producer, parentOperationID, originID, cause)
}

func stopTurnChildByOrigin(ctx context.Context, cfg Config, producer *conversation.WorkProducer, parentOperationID, originID seam.OpaqueID, cause message.CancellationCause) (message.ChildStopDisposition, error) {
	key, _ := json.Marshal([]string{"gormlin.parent-turn-child-stop.v1", string(parentOperationID), string(originID)})
	sum := sha256.Sum256(key)
	stopped, err := cfg.Store.StopChildWorkForOrigin(ctx, producer, seam.OpaqueID(hex.EncodeToString(sum[:])), originID, seam.WorkStopCause(cause))
	if err != nil {
		return "", err
	}
	return observeTurnChildStop(ctx, cfg, originID, stopped, cause)
}

func observeTurnChildStop(ctx context.Context, cfg Config, originID seam.OpaqueID, stopped seam.WorkerRosterStopReply, cause message.CancellationCause) (message.ChildStopDisposition, error) {
	switch stopped.Disposition {
	case "stopped":
		if stopped.Stop == nil || stopped.Stop.StopID == "" || stopped.Stop.OperationID == "" || stopped.Stop.ReceiptID == "" || stopped.Stop.Command.ChildWorkOriginID != originID {
			return "", errors.New("child stop has no qualified pre-admission receipt")
		}
		return message.ChildStopStopped, nil
	case "already_finished":
		if stopped.Invocation == nil || stopped.Invocation.WorkOriginID != originID || !observedTerminalChildInvocation(stopped.Invocation) {
			return "", errors.New("child stop has no observed terminal invocation")
		}
		return message.ChildStopAlreadyTerminal, nil
	case "cancel_requested":
		if stopped.Invocation == nil || stopped.WorkStop == nil || stopped.WorkStop.StopID == "" || stopped.WorkStop.CommandID == "" || stopped.Invocation.WorkOriginID != originID || stopped.WorkStop.WorkOriginID != originID || stopped.WorkStop.LatestOperationID != stopped.Invocation.Accepted.OperationID || stopped.WorkStop.InvocationSequence != stopped.Invocation.Sequence {
			return "", errors.New("child stop has no matching latest-operation receipt")
		}
		return cancelTurnChildInvocation(ctx, cfg, stopped.Invocation.Accepted.OperationID, cause)
	default:
		return "", errors.New("child stop returned an unrecognized disposition")
	}
}

func observedTerminalChildInvocation(inv *seam.WorkInvocation) bool {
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
	case seam.CompletedBeforeCancel:
		return message.ChildStopAlreadyTerminal, nil
	case seam.CancelNotFound:
		return "", errors.New("child cancellation was not confirmed; the exact operation was not found")
	default:
		return "", errors.New("child cancellation returned an unrecognized outcome")
	}
}
