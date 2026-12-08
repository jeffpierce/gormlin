package message

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resumePolicySummary requalifies the exact in-progress summary source, issues
// its retained pending chunk first, then continues only at the saved offset.
// The pending chunk is the request requalification built and matched to its
// saved digest; it is sent as is, never refitted. Everything before the first
// admission settles typed (held_summary_source_unmatched) or is a real
// dependency (the checkpoint read); a chunk that cannot fit after admission
// settles as a typed framing failure. Neither is a plain error the restore
// loop would retry every second.
func (a *Authority) resumePolicySummary(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	outerRuntime seam.DispatchRequest, state policyCheckpointState) (seam.DispatchRequest, error) {
	if job == nil || job.op == nil || state.Summary == nil || state.Outer == nil || job.policyStream == nil {
		return outerRuntime, summaryResumeMismatch("retained context summary continuation is incomplete")
	}
	outer, err := restorePolicyRequest(*state.Outer, outerRuntime)
	if err != nil {
		return outerRuntime, summaryResumeMismatch("restore the retained outer request: %v", err)
	}
	appendRelatedGoalPrompt(job, &outer)
	if outer.Command.OperationID != job.cmd.OperationID || outer.Command.ConversationID != job.cmd.ConversationID ||
		outer.Command.ConversationHeadID != job.cmd.ConversationHeadID || outer.Command.ExpectedConversationGeneration != job.cmd.ExpectedConversationGeneration {
		return outerRuntime, summaryResumeMismatch("retained context summary belongs to a different accepted head")
	}
	store, supported := a.store.(seam.ContextCheckpointStore)
	if !supported {
		return outerRuntime, summaryResumeMismatch("the checkpoint store cannot reload the parent context checkpoint")
	}
	target := seam.ContextCheckpointTarget{ConversationID: job.cmd.ConversationID, HeadID: job.cmd.ConversationHeadID,
		Generation: job.cmd.ExpectedConversationGeneration, OperationID: job.op.operationID}
	if outer.WorkingTurns != nil {
		target.WorkingRevision = outer.WorkingTurns.Revision
	}
	parent, err := store.LoadContextCheckpoint(ctx, target)
	if err != nil {
		// The one dependency wait left: a failed store read is not saved data
		// that disagrees. It is typed, so the restore loop's dependency WARN
		// names this step and the store's own (redacted) cause while it waits.
		return outerRuntime, policyUnavailable("policy_summary_parent_checkpoint",
			fmt.Sprintf("Could not reload the parent context checkpoint for conversation %s", job.cmd.ConversationID), err)
	}
	cursor := *state.Summary
	if (parent == nil && cursor.ParentCheckpointID != "") || (parent != nil && parent.ID != cursor.ParentCheckpointID) {
		return outerRuntime, summaryResumeMismatch("retained parent context checkpoint changed while summary was parked")
	}
	if cursor.SourceView != "" && !contextplan.ValidSourceView(cursor.SourceView) {
		return outerRuntime, retiredSummaryViewFailure(cursor.SourceView)
	}
	summaryBudget, err := cursor.summaryBudget()
	if err != nil {
		return outerRuntime, err
	}
	keepTail := summaryBudget.KeepTail
	if err := a.ensureHistoryFloor(ctx, job, &outer, parent, "parked_summary_parent_does_not_cover_floor"); err != nil {
		return outerRuntime, summaryResumeMismatch("complete the retained outer history: %v", err)
	}
	projected, err := contextplan.Project(outer, parent)
	if err != nil {
		return outerRuntime, summaryResumeMismatch("project the retained outer request: %v", err)
	}
	// requalify is the one decision on the pending instruction: an unknown
	// version settles as typed held_summary_source_unmatched (never a wait).
	plan, preparedPending, err := requalifyPolicySummarySource(cursor, state, outer, projected, parent, keepTail, job)
	if err != nil {
		return outerRuntime, err
	}
	a.log.Debug("message: retained summary source view requalified", "module", "message",
		"operation_id", job.op.operationID, "source_view", plan.SourceView,
		"legacy_cursor", cursor.SourceView == "", "source_bytes", len(plan.Source),
		"prepared_source_digest", summaryPreparationDigest(plan.Source))
	cursor.SourceView, cursor.PreparedSourceDigest = plan.SourceView, summaryPreparationDigest(plan.Source)
	if err = validateCompletedSummaryAttempts(cursor, state.UsageAttemptIDs, job); err != nil {
		return outerRuntime, summaryResumeMismatch("%v", err)
	}
	job.policyOuterRequest = &outer
	job.policySummary = &cursor
	job.policyPendingRequest = &preparedPending
	defer func() { job.policySummary = nil }()

	summary := cursor.RollingSummary
	attempts := append([]seam.OpaqueID(nil), cursor.CompletedAttemptIDs...)
	remaining := plan.Source[cursor.SourceOffset:]
	index := cursor.ChunkIndex
	usedInstruction := "" // the instruction of the last accepted chunk's request; receipts name it
	for {
		if err = ctx.Err(); err != nil {
			return outerRuntime, err
		}
		chunkBase, retryAlreadyUsed := projected, false
		var request seam.DispatchRequest
		var chunkBytes int
		var estimated int64
		var unframed error // set when the full prompt cannot frame this chunk: the compact prompt is tried, as a fresh run does
		offset := len(plan.Source) - len(remaining)
		if index == cursor.ChunkIndex {
			// The retained request, already rebuilt and matched to its saved
			// digest by requalification: sent as is, not refitted here.
			chunkBase.ContextSummaryRetry = cursor.RetryPending
			retryAlreadyUsed = cursor.RetryPending
			request, chunkBytes, estimated = preparedPending, cursor.PendingSourceBytes, contextplan.Estimate(preparedPending)
		} else {
			request, chunkBytes, estimated, unframed = resumedSummaryChunk(chunkBase, plan, cursor, summary, offset,
				summaryBudget, cursor.OutputTokens, false)
			if unframed != nil && !cannotFrameSummaryChunk(plan.SourceView, unframed) {
				return outerRuntime, a.failResumedChunk(job, plan.SourceView, index+1, unframed, attempts)
			}
		}
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				summaryBudget, cursor.OutputTokens, cursor.EstimatedTokensBefore, cursor.ModelWindow, retryAttempts, cursor.Manual)
		}
		var (
			candidate, sent string
			used            int
			lastEstimate    int64
			chunkAttempts   []seam.OpaqueID
			summaryErr      error
		)
		if unframed != nil {
			// The same fallback a fresh run takes (context_summary_run.go): the compact prompt
			// under the saved budget, its cursor retained as the chunk's first attempt.
			candidate, used, lastEstimate, chunkAttempts, sent, summaryErr = a.summarizeUnframedChunk(ctx, job, adapter,
				chunkBase, plan, summary, summaryBudget, cursor.OutputTokens, attempts, offset, index+1, retainRetry, unframed)
		} else {
			if index != cursor.ChunkIndex {
				if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, chunkBytes, index,
					summaryBudget, cursor.OutputTokens, cursor.EstimatedTokensBefore, cursor.ModelWindow, attempts, cursor.Manual); err != nil {
					return outerRuntime, err
				}
			}
			candidate, used, lastEstimate, chunkAttempts, sent, summaryErr = a.summarizeContextChunkWithRetry(ctx, job, adapter,
				chunkBase, request, plan.SourceView, summary, plan.Source, offset, summaryBudget, cursor.OutputTokens,
				chunkBytes, estimated, retryAlreadyUsed, attempts, retainRetry, index+1)
		}
		attempts = append(attempts, chunkAttempts...)
		var framing *contextSummaryFramingFailure
		if unframed != nil && errors.As(summaryErr, &framing) && !framing.CompactRequestSent {
			// Neither prompt can frame it, and nothing was sent for this chunk.
			return outerRuntime, a.failResumedChunk(job, plan.SourceView, index+1, summaryErr, attempts)
		}
		if summaryErr != nil {
			var attempt seam.OpaqueID
			if len(chunkAttempts) > 0 {
				attempt = chunkAttempts[len(chunkAttempts)-1]
			}
			job.noteSummaryRejected(summaryErr, lastEstimate, attempt)
			return outerRuntime, summaryErr
		}
		if len(chunkAttempts) == 0 || strings.TrimSpace(candidate) == "" {
			return outerRuntime, errContextSummaryUnusable
		}
		usedInstruction = sent
		a.noteBriefCarry(job, sentSummaryFormat(plan.SourceView, usedInstruction), index+1, carriedBrief(projected, summary), candidate)
		summary = candidate
		remaining = remaining[used:]
		if remaining == "" {
			break
		}
		index++
	}
	prepared, err := a.saveResumedContextSummary(ctx, job, outer, target, parent, plan, summary, attempts, cursor, usedInstruction)
	if err != nil {
		return outerRuntime, err
	}
	return prepared, nil
}

func validateCompletedSummaryAttempts(cursor policySummaryCursor, usageIDs []seam.OpaqueID, job *dispatchJob) error {
	if cursor.ChunkIndex > len(cursor.CompletedAttemptIDs) || len(cursor.CompletedAttemptIDs) > len(usageIDs) ||
		(cursor.RetryPending && len(cursor.CompletedAttemptIDs) <= cursor.ChunkIndex) {
		return errors.New("message: retained context summary attempt cursor is inconsistent")
	}
	if !orderedSummaryIDsPresent(cursor.CompletedAttemptIDs, usageIDs) || !orderedSummaryIDsPresent(cursor.CompletedAttemptIDs, job.usageAttemptIDs) {
		return errors.New("message: completed context summary attempts do not match the stored operation")
	}
	return nil
}

func orderedSummaryIDsPresent(expected, actual []seam.OpaqueID) bool {
	next := 0
	for _, id := range actual {
		if next < len(expected) && expected[next] == id {
			next++
		}
	}
	return next == len(expected)
}

func (a *Authority) saveResumedContextSummary(ctx context.Context, job *dispatchJob, outer seam.DispatchRequest,
	target seam.ContextCheckpointTarget, parent *seam.ContextCheckpoint, plan contextplan.Plan, summary string,
	attempts []seam.OpaqueID, cursor policySummaryCursor, usedInstruction string) (seam.DispatchRequest, error) {
	if strings.TrimSpace(summary) == "" {
		return outer, errors.New("message: resumed context summary is empty")
	}
	created := seam.ContextCheckpoint{ID: seam.NewOpaqueID(), ConversationID: target.ConversationID,
		Method: seam.ContextSummaryMethod, Trigger: "auto-threshold", CoveredHeadID: target.HeadID,
		CoveredGeneration: plan.CoveredGeneration, SourceDigest: plan.SourceDigest,
		Summary: summary, CreatedByOperationID: target.OperationID,
		SummaryUsageAttemptIDs: append([]seam.OpaqueID(nil), attempts...),
		ModelWindow:            cursor.ModelWindow, SummarizedTurns: plan.SummarizedTurns,
		EstimatedTokensBefore: cursor.EstimatedTokensBefore, CreatedAt: time.Now().UTC()}
	if cursor.Manual {
		created.Trigger = "manual"
	}
	if cursor.RecoveryBound {
		created.Trigger = "provider-overflow"
	}
	if parent != nil {
		created.ParentID = parent.ID
	}
	if plan.CoveredWorkingSequence > 0 {
		created.WorkingOperationID, created.CoveredWorkingSequence = target.OperationID, plan.CoveredWorkingSequence
		created.SourceWorkingRevision = target.WorkingRevision
	}
	if created.CoveredGeneration != target.Generation {
		return outer, errors.New("message: resumed context summary did not cover the accepted history head")
	}
	prepared, err := contextplan.Project(outer, &created)
	if err != nil {
		return outer, err
	}
	candidate := prepared
	candidate.ContextCheckpointFact = created.HostFact()
	toolTokens, _ := job.deliveredToolTokens(cursor.PreparationWindowTokens)
	created.EstimatedTokensAfter = contextplan.Estimate(candidate) + toolTokens
	if !cursor.Manual && created.EstimatedTokensAfter >= cursor.EstimatedTokensBefore {
		return outer, errors.New("message: resumed context summary did not reduce the provider request")
	}
	fitLimit := cursor.FinalFitLimitTokens
	if created.EstimatedTokensAfter > fitLimit {
		return outer, fmt.Errorf("message: resumed context summary exceeds the frozen usable input budget: estimated %d, budget %d", created.EstimatedTokensAfter, fitLimit)
	}
	store, ok := a.store.(seam.ContextCheckpointStore)
	if !ok {
		return outer, errors.New("message: context checkpoint store is unavailable")
	}
	if err := store.SaveContextCheckpoint(ctx, target, created); err != nil {
		return outer, fmt.Errorf("message: save resumed context checkpoint: %w", err)
	}
	appendCompletedContextCheckpoint(job, &prepared, created)
	prepared.Keyframe = candidate.Keyframe
	a.mu.Lock()
	job.op.forceContextSummary = false
	a.mu.Unlock()
	a.recordSummaryCheckpoint(job.op, created, cursor.Manual)
	prepared.Keyframe = strings.ReplaceAll(prepared.Keyframe, "context trimmed: unknown", "context compacted: yes; checkpoint "+string(created.ID))
	brief := checkBrief(summary, sentSummaryFormat(plan.SourceView, usedInstruction))
	a.log.Info("message: resumed conversation context compaction completed", append([]any{"module", "message",
		"operation_id", job.op.operationID, "conversation_id", target.ConversationID,
		"checkpoint_id", created.ID, "estimated_tokens_before", created.EstimatedTokensBefore,
		"estimated_tokens_after", created.EstimatedTokensAfter}, brief.attrs()...)...)
	a.warnIncompleteBrief(brief, "summary", "operation_id", job.op.operationID, "conversation_id", target.ConversationID,
		"checkpoint_id", created.ID, "kind", "policy_resumed")
	return prepared, nil
}
