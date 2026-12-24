package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errContextRolloverBoundary = errors.New("controlled context rollover requested at the retained tool boundary")

func (a *Authority) RequestControlledCompaction(ctx context.Context, start seam.ContextRolloverStart) (seam.ContextRollover, error) {
	if a.requestContextRollover == nil {
		return seam.ContextRollover{}, errors.New("controlled compaction is unavailable")
	}
	a.mu.Lock()
	op := a.inFlight[start.SourceOperationID]
	valid := op != nil && op.conversationID == start.Attachment.ConversationID
	if valid {
		start.ActiveInput = op.handoffInput
	}
	if valid && op.contextCompactionTrigger == "slash" {
		start.Trigger = "slash"
	}
	a.mu.Unlock()
	if !valid {
		return seam.ContextRollover{}, errors.New("controlled compaction must name the caller's active conversation operation")
	}
	result, err := a.requestContextRollover(ctx, start)
	if err != nil {
		return result, err
	}
	a.mu.Lock()
	if a.inFlight[start.SourceOperationID] == op {
		op.contextRolloverID = result.CommandID
	}
	a.mu.Unlock()
	// The route this turn ran on is kept with the command: a recovery pass
	// that finishes the command later starts the continuation turn on it.
	a.noteControlledCompactionRoute(op, result.CommandID)
	a.noteControlledCompactionRecorded(op, result.CommandID, start.PreparedHandoff)
	return result, nil
}

func (a *Authority) contextBoundaryRequested(op *opState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return op.contextRolloverID != ""
}

func (a *Authority) finishControlledContext(op *opState, outcome seam.Outcome) {
	if a.finishContextRollover == nil || op.contextRolloverID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	finishStarted := time.Now()
	results, err := a.finishContextRollover(ctx, op.operationID)
	a.logControlledCompactionFinished(op, finishStarted, results, err)
	if err != nil {
		continuation := "the recovery pass decides"
		if cause := a.continuationStopCause(op, outcome); cause != "" {
			// The turn that asked for this compaction was stopped. The
			// recovery pass finishes the compaction later; it must not start
			// a turn for a turn the operator stopped.
			a.noteControlledContinuationStopped(op.contextRolloverID)
			continuation = "withheld; " + cause
		}
		a.log.Warn("message: controlled compaction retained for recovery", "effect", "the compaction result is kept and recovery finishes it later", "module", "message", "operation_id", op.operationID,
			"conversation_id", op.conversationID, "command_id", op.contextRolloverID, "cause", err, "continuation", continuation)
	}
	for _, result := range results {
		if result.Successor == nil {
			// Continued in place: the same chat drains what arrived meanwhile,
			// and an agent-initiated compaction also gets the turn it asked for.
			if result.Phase == "committed" {
				a.continueAfterControlledCompaction(ctx, op, outcome, result)
				a.scheduleInbox(result.Predecessor.ConversationID)
			}
			continue
		}
		a.mu.Lock()
		owner, known := a.inboxOwners[result.Predecessor.ConversationID]
		a.mu.Unlock()
		if !known {
			continue
		}
		if resolved, _, err := a.resolveContextInbox(ctx, owner); err == nil {
			a.scheduleInbox(resolved.ConversationID)
		}
	}
}
