package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cloneContent(content seam.Content) seam.Content {
	copy := content
	copy.Blocks = append([]seam.ContentBlock(nil), content.Blocks...)
	return copy
}

func (a *Authority) ordinaryToolBoundary(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence, blocks []seam.ContentBlock) error {
	if job == nil || job.binding.ExecutionMode != seam.ExecutionModeOrdinary || a.live == nil {
		return nil
	}
	if err := a.ordinaryRecordRound(ctx, job, working, blocks); err != nil {
		return err
	}
	if err := a.prepareInboxBoundary(ctx, job, working); err != nil {
		return err
	}
	return nil
}

// ordinaryRecordRound preserves provider/tool ordering in the durable
// WorkingTurn journal. Tool calls are assistant content; retained tool
// results are user content and must never be folded into an assistant turn.
func (a *Authority) ordinaryRecordRound(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence, blocks []seam.ContentBlock) error {
	var assistant []seam.ContentBlock
	flush := func() error {
		if len(assistant) == 0 {
			return nil
		}
		turn := seam.WorkingTurn{Sequence: uint64(len(working.Turns)), Role: seam.WorkingTurnAssistant,
			Content: seam.Content{Blocks: append([]seam.ContentBlock(nil), assistant...)}}
		if err := a.ordinaryRecordTurn(ctx, job, working, turn); err != nil {
			return err
		}
		assistant = nil
		return nil
	}
	for _, block := range blocks {
		if block.Type != seam.ContentBlockToolResult {
			assistant = append(assistant, block)
			continue
		}
		if err := flush(); err != nil {
			return err
		}
		turn := seam.WorkingTurn{Sequence: uint64(len(working.Turns)), Role: seam.WorkingTurnUser,
			Content: seam.Content{Blocks: []seam.ContentBlock{block}}}
		if err := a.ordinaryRecordTurn(ctx, job, working, turn); err != nil {
			return err
		}
	}
	return flush()
}

func (a *Authority) ordinaryRecordAssistant(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence, blocks []seam.ContentBlock) error {
	if len(blocks) == 0 || job == nil || job.binding.ExecutionMode != seam.ExecutionModeOrdinary || a.live == nil || working == nil {
		return nil
	}
	a.mu.Lock()
	v := a.live.invocations[job.op.operationID]
	target := seam.LiveControlTarget{}
	if v != nil {
		target = cloneLiveControlTarget(v.target)
	}
	a.mu.Unlock()
	turn := seam.WorkingTurn{Sequence: uint64(len(working.Turns)), Role: seam.WorkingTurnAssistant,
		Content: seam.Content{Blocks: append([]seam.ContentBlock(nil), blocks...)}, SourceUsageAttemptID: target.UsageAttemptID}
	return a.ordinaryRecordTurn(ctx, job, working, turn)
}

func (a *Authority) ordinaryRecordTurn(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence, turn seam.WorkingTurn) error {
	if job != nil && turn.SourceUsageAttemptID == "" {
		a.mu.Lock()
		if v := a.live.invocations[job.op.operationID]; v != nil {
			turn.SourceUsageAttemptID = v.target.UsageAttemptID
		}
		a.mu.Unlock()
	}
	// Provider/tool content has already been produced at this boundary. Keep
	// its exact journal evidence durable even when cancellation landed while
	// the host was returning from a tool or provider call. This context is
	// used only by AppendWorkingTurns; provider, tool, wait, Steer, and
	// continuation paths retain the original cancellation context.
	persistCtx, release := workingTurnPersistenceContext(ctx)
	defer release()
	return a.appendWorking(persistCtx, working, currentOrdinaryTarget(a, job), turn)
}

func currentOrdinaryTarget(a *Authority, job *dispatchJob) seam.LiveControlTarget {
	if a == nil || job == nil || a.live == nil {
		return seam.LiveControlTarget{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.live.invocations[job.op.operationID]; v != nil {
		return cloneLiveControlTarget(v.target)
	}
	return seam.LiveControlTarget{}
}

func (a *Authority) appendWorking(ctx context.Context, working *seam.WorkingTurnSequence, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	journal, ok := a.store.(seam.WorkingTurnJournal)
	working.Turns = append(working.Turns, turn)
	if !ok {
		return nil
	}
	revision, err := journal.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: working.Revision, Turns: []seam.WorkingTurn{turn}})
	if err == nil && revision != turn.Sequence {
		err = seam.TypedError{Code: seam.CodeCommitConflict, Phase: seam.PhaseReconciliation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
			Presentation: seam.PresentationOperatorAttention, Message: "Retained working context advanced beyond this append.",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "working_turn_revision_mismatch"}}
	}
	if err != nil {
		working.Turns = working.Turns[:len(working.Turns)-1]
		if a.log != nil {
			code, cause := workingTurnAppendDiagnostic(err)
			var typed seam.TypedError
			if errors.As(err, &typed) {
				code, cause = string(typed.Code), typed.UnderlyingCause.Type
			}
			a.log.Warn("message: working turn retention failed", "receipt", true,
				"module", "message", "decision_point", "working_turn_append",
				"operation_id", target.OperationID, "usage_attempt_id", target.UsageAttemptID,
				"expected_revision", working.Revision, "turn_sequence", turn.Sequence,
				"turn_role", turn.Role, "error_code", code, "cause_type", cause)
		}
		return err
	}
	working.Revision = revision
	return nil
}
