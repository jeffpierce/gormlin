package message

import (
	"encoding/hex"
	"errors"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// snapshotPolicyStream reads the one operation stream cursor at the denied
// provider boundary. Summary chunks have their own collector, so the enclosing
// operation's stream remains the retained publication cursor for either phase.
func (s *sequencedSink) snapshotPolicyStream() policyStreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return policyStreamState{StreamID: s.streamID, NextSequence: s.expectedSeq,
		Accumulated: append([]seam.ContentBlock(nil), s.acc...)}
}

func (a *Authority) preparePolicyPark(job *dispatchJob, attemptID seam.OpaqueID, prepared, canonical seam.DispatchRequest) (seam.PolicyParkPreparation, error) {
	if job == nil || job.op == nil || job.policyStream == nil {
		return seam.PolicyParkPreparation{}, errors.New("message: the pending boundary has no original operation stream")
	}
	state := policyCheckpointState{Pending: capturePolicyRequest(prepared), Canonical: capturePolicyRequest(canonical),
		Stream: job.policyStream.snapshotPolicyStream(), ResponseParts: job.policyResponseParts, Summary: job.policySummary}
	a.mu.Lock()
	state.ForceContextSummary = job.op.forceContextSummary
	a.mu.Unlock()
	if prepared.Purpose == "context_compaction" && job.policyOuterRequest != nil {
		outer := capturePolicyRequest(*job.policyOuterRequest)
		state.Outer = &outer
		if state.Summary != nil {
			cursor := *state.Summary
			cursor.WithoutGoalControlHistory = true
			for _, events := range job.policyOuterRequest.HostGoalControlHistory {
				if len(events) != 0 {
					cursor.WithoutGoalControlHistory = false
					break
				}
			}
			state.Summary = &cursor
		}
	}
	return makePolicyParkPreparation(job, attemptID, state)
}

func retainPolicySummaryCursor(job *dispatchJob, plan contextplan.Plan, parent *seam.ContextCheckpoint,
	request seam.DispatchRequest, remaining, summary string, consumed, index int, budget contextSummaryBudget, outputTokens, before int64,
	observed *seam.UsageModelWindow, attempts []seam.OpaqueID, manual bool) error {
	// New parks bind the prompt: a compact and a full retry of one span must not
	// share a digest.
	digest, err := PendingRequestDigest(PendingDigestV2, request)
	if err != nil {
		return err
	}
	cursor := &policySummaryCursor{SourceDigest: plan.SourceDigest, SourceView: plan.SourceView,
		PreparedSourceDigest: summaryPreparationDigest(plan.Source), CoveredGeneration: plan.CoveredGeneration,
		CoveredWorkingSequence: plan.CoveredWorkingSequence, SummarizedTurns: plan.SummarizedTurns,
		WindowTokens: budget.Window, BudgetVersion: contextSummaryBudgetVersion,
		ProviderWindowTokens: budget.ProviderWindow, PreparationWindowTokens: budget.PreparationWindow,
		KeepTailTokens: budget.KeepTail, FinalFitLimitTokens: budget.FinalFitLimit,
		EstimateScale: budget.Scale, RecoveryBound: budget.RecoveryBound,
		OutputTokens: outputTokens, PendingOutputTokens: request.MaxTokens,
		RetryPending: request.ContextSummaryRetry, EstimatedTokensBefore: before, ModelWindow: observed,
		SourceOffset: len(plan.Source) - len(remaining), PendingSourceBytes: consumed, ChunkIndex: index,
		RollingSummary: summary, CompletedAttemptIDs: append([]seam.OpaqueID(nil), attempts...),
		PendingRequestDigest: hex.EncodeToString(digest[:]),
		PendingDigestVersion: PendingDigestV2, Manual: manual}
	if request.ContextSummaryRetry && request.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction {
		cursor.PendingInstructionVersion = contextbrief.CompactVersion
	}
	if parent != nil {
		cursor.ParentCheckpointID = parent.ID
	}
	job.policySummary = cursor
	return nil
}
