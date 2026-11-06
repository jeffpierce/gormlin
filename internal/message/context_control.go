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
	valid := op != nil && !op.terminal && op.conversationID == start.Attachment.ConversationID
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
	a.noteControlledCompactionRecorded(op, result.CommandID)
	return result, nil
}

func (a *Authority) RequestSummarizeCompaction(ctx context.Context, operationID seam.OpaqueID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	op := a.inFlight[operationID]
	if op == nil || op.terminal {
		return errors.New("summary compaction must name the caller's active operation")
	}
	op.forceContextSummary = true
	return nil
}

func (a *Authority) contextBoundaryRequested(op *opState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return op.contextRolloverID != ""
}

func (a *Authority) finishControlledContext(op *opState) {
	if a.finishContextRollover == nil || op.contextRolloverID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	finishStarted := time.Now()
	results, err := a.finishContextRollover(ctx, op.operationID)
	a.logControlledCompactionFinished(op, finishStarted, results, err)
	if err != nil {
		a.log.Warn("message: controlled compaction retained for recovery", "effect", "the compaction result is kept and recovery finishes it later", "module", "message", "operation_id", op.operationID,
			"conversation_id", op.conversationID, "command_id", op.contextRolloverID, "cause", err)
	}
	for _, result := range results {
		if result.Successor == nil {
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
