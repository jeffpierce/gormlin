package message

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resumePolicySummary requalifies the exact in-progress summary source, issues
// its retained pending chunk first, then continues only at the saved offset.
func (a *Authority) resumePolicySummary(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	outerRuntime seam.DispatchRequest, state policyCheckpointState) (seam.DispatchRequest, error) {
	if job == nil || job.op == nil || state.Summary == nil || state.Outer == nil || job.policyStream == nil {
		return outerRuntime, errors.New("message: retained context summary continuation is incomplete")
	}
	outer, err := restorePolicyRequest(*state.Outer, outerRuntime)
	if err != nil {
		return outerRuntime, err
	}
	appendRelatedGoalPrompt(job, &outer)
	if outer.Command.OperationID != job.cmd.OperationID || outer.Command.ConversationID != job.cmd.ConversationID ||
		outer.Command.ConversationHeadID != job.cmd.ConversationHeadID || outer.Command.ExpectedConversationGeneration != job.cmd.ExpectedConversationGeneration {
		return outerRuntime, errors.New("message: retained context summary belongs to a different accepted head")
	}
	store, supported := a.store.(seam.ContextCheckpointStore)
	if !supported {
		return outerRuntime, errors.New("message: retained context summary checkpoint store is unavailable")
	}
	target := seam.ContextCheckpointTarget{ConversationID: job.cmd.ConversationID, HeadID: job.cmd.ConversationHeadID,
		Generation: job.cmd.ExpectedConversationGeneration, OperationID: job.op.operationID}
	if outer.WorkingTurns != nil {
		target.WorkingRevision = outer.WorkingTurns.Revision
	}
	parent, err := store.LoadContextCheckpoint(ctx, target)
	if err != nil {
		return outerRuntime, fmt.Errorf("message: reload parent context checkpoint: %w", err)
	}
	cursor := *state.Summary
	if (parent == nil && cursor.ParentCheckpointID != "") || (parent != nil && parent.ID != cursor.ParentCheckpointID) {
		return outerRuntime, errors.New("message: retained parent context checkpoint changed while summary was parked")
	}
	if cursor.SourceView != "" && !contextplan.ValidSourceView(cursor.SourceView) {
		return outerRuntime, retiredSummaryViewFailure(cursor.SourceView)
	}
	pendingCompact, knownInstruction := cursor.pendingInstruction()
	if !knownInstruction {
		a.log.Warn("message: retained summary refused: unknown pending instruction version", "module", "message",
			"operation_id", job.op.operationID, "pending_instruction_version", cursor.PendingInstructionVersion,
			"decision", "refuse_resume", "cause", "unknown_pending_instruction_version")
		return outerRuntime, fmt.Errorf("message: retained context summary names an unknown pending instruction version %q", cursor.PendingInstructionVersion)
	}
	summaryBudget, err := cursor.summaryBudget()
	if err != nil {
		return outerRuntime, err
	}
	keepTail := summaryBudget.KeepTail
	projected, err := contextplan.Project(outer, parent)
	if err != nil {
		return outerRuntime, err
	}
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
		return outerRuntime, err
	}
	job.policyOuterRequest = &outer
	job.policySummary = &cursor
	job.policyPendingRequest = &preparedPending
	defer func() { job.policySummary = nil }()

	summary := cursor.RollingSummary
	attempts := append([]seam.OpaqueID(nil), cursor.CompletedAttemptIDs...)
	remaining := plan.Source[cursor.SourceOffset:]
	index := cursor.ChunkIndex
	usedInstruction := "" // the instruction the chunk now in flight carries; receipts name it
	for {
		if err = ctx.Err(); err != nil {
			return outerRuntime, err
		}
		chunkBase, chunkOutputTokens := projected, cursor.OutputTokens
		retryAlreadyUsed, compactPending := false, false
		if index == cursor.ChunkIndex && cursor.RetryPending {
			chunkBase.ContextSummaryRetry = true
			chunkOutputTokens = cursor.pendingOutputTokens()
			retryAlreadyUsed, compactPending = true, pendingCompact
		}
		request, chunkBytes, estimated, fitErr := resumedSummaryChunk(chunkBase, plan, cursor, summary, len(plan.Source)-len(remaining),
			summaryBudget, chunkOutputTokens, compactPending)
		if fitErr != nil {
			a.log.Warn("message: resumed summary chunk could not be rebuilt", "module", "message", "operation_id", job.op.operationID,
				"chunk", index+1, "source_view", plan.SourceView, "compact_pending", compactPending, "decision", "fail_resume", "cause", fitErr.Error())
			return outerRuntime, fitErr
		}
		usedInstruction = request.ContextPreparationInstructions
		if index != cursor.ChunkIndex {
			if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, chunkBytes, index,
				summaryBudget, cursor.OutputTokens, cursor.EstimatedTokensBefore, cursor.ModelWindow, attempts, cursor.Manual); err != nil {
				return outerRuntime, err
			}
		}
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			usedInstruction = retryRequest.ContextPreparationInstructions
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				summaryBudget, cursor.OutputTokens, cursor.EstimatedTokensBefore, cursor.ModelWindow, retryAttempts, cursor.Manual)
		}
		candidate, used, lastEstimate, chunkAttempts, summaryErr := a.summarizeContextChunkWithRetry(ctx, job, adapter,
			chunkBase, request, plan.SourceView, summary, remaining, summaryBudget, cursor.OutputTokens,
			chunkBytes, estimated, retryAlreadyUsed, attempts, retainRetry, index+1)
		attempts = append(attempts, chunkAttempts...)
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
		a.noteBriefCarry(job, resumedSummaryFormat(plan.SourceView, usedInstruction), index+1, carriedBrief(projected, summary), candidate)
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

func validSummaryChunkBounds(source string, offset, size int) bool {
	end := offset + size
	return size > 0 && offset >= 0 && offset < len(source) && end >= offset && end <= len(source) &&
		(offset == 0 || utf8.RuneStart(source[offset])) && (end == len(source) || utf8.RuneStart(source[end]))
}

func matchesSummaryPendingDigest(cursor policySummaryCursor, pending seam.DispatchRequest) bool {
	raw, err := json.Marshal(capturePolicyRequest(pending))
	if err != nil {
		return false
	}
	digest := sha256.Sum256(raw)
	actual, err := hex.DecodeString(cursor.PendingRequestDigest)
	return err == nil && len(actual) == sha256.Size && string(actual) == string(digest[:])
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
	brief := checkBrief(summary, resumedSummaryFormat(plan.SourceView, usedInstruction))
	a.log.Info("message: resumed conversation context compaction completed", append([]any{"module", "message",
		"operation_id", job.op.operationID, "conversation_id", target.ConversationID,
		"checkpoint_id", created.ID, "estimated_tokens_before", created.EstimatedTokensBefore,
		"estimated_tokens_after", created.EstimatedTokensAfter}, brief.attrs()...)...)
	a.warnIncompleteBrief(brief, "summary", "operation_id", job.op.operationID, "conversation_id", target.ConversationID,
		"checkpoint_id", created.ID, "kind", "policy_resumed")
	return prepared, nil
}

// resumedSummaryFormat names the instruction the chunk carried, else the view's.
func resumedSummaryFormat(view, instruction string) summaryFormat {
	if format, ok := summaryFormatForInstruction(instruction); ok {
		return format
	}
	return summaryFormatFor(view)
}

// resumedSummaryChunk prepares the next chunk at the saved offset: legacy views
// keep their old fitting, v2 uses the attributed chunker, and a pending compact
// retry is rebuilt at its saved size and must match the parked digest.
func resumedSummaryChunk(base seam.DispatchRequest, plan contextplan.Plan, cursor policySummaryCursor, summary string,
	offset int, budget contextSummaryBudget, tokens int64, compactPending bool) (seam.DispatchRequest, int, int64, error) {
	limit := budget.inputLimit(tokens)
	if contextplan.LegacySourceView(plan.SourceView) {
		if compactPending {
			return seam.DispatchRequest{}, 0, 0, errors.New("message: a legacy source view cannot have a compact retry pending")
		}
		return nextContextSummaryChunkWithin(base, plan.SourceView, summary, plan.Source[offset:], limit, tokens)
	}
	if !compactPending {
		return nextAttributedSummaryChunk(base, summary, plan.Source, offset, limit, tokens)
	}
	size := cursor.PendingSourceBytes
	if !validSummaryChunkBounds(plan.Source, offset, size) {
		return seam.DispatchRequest{}, 0, 0, errors.New("message: pending compact chunk bounds are outside the source")
	}
	spans, err := attributedSourceSpans(plan.Source)
	if err != nil {
		return seam.DispatchRequest{}, 0, 0, err
	}
	request := contextSummaryRequest(base, plan.SourceView, summary, attributedChunkText(plan.Source, offset, offset+size, spans), tokens)
	request.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	estimate := contextplan.Estimate(request)
	switch {
	case estimate > limit:
		return seam.DispatchRequest{}, 0, 0, fmt.Errorf("%w: compact pending chunk estimates %d, input budget %d", errContextSummaryFraming, estimate, limit)
	case !matchesSummaryPendingDigest(cursor, request):
		return seam.DispatchRequest{}, 0, 0, errors.New("message: rebuilt compact pending request differs from the parked request digest")
	}
	return request, size, estimate, nil
}
