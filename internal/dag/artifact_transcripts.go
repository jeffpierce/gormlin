package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveRunTranscriptTargets discovers only the run parent lineage and the
// accepted invocations on each exact admitted Jobs attempt. Each continuation
// is read through conversation's complete qualified-chain authority.
func (s *Store) ResolveRunTranscriptTargets(ctx context.Context, run seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	if s == nil || run == "" {
		return nil, invalid("artifact_transcript_run", "A retained Jobs run is required.")
	}
	doc, err := s.copyRun(run)
	if err != nil {
		return nil, err
	}
	lineage, err := s.conversations.ReadInboxLineageReadTx(ctx, nil, doc.Parent)
	if err != nil {
		return nil, err
	}
	out := []seam.RunTranscriptTarget{}
	for _, c := range lineage {
		out = append(out, seam.RunTranscriptTarget{RunID: run, ConversationID: c.ConversationID, StandingAgentID: c.StandingAgentID, HeadID: c.HeadID, Generation: c.Generation})
	}
	for _, t := range doc.Tasks {
		for _, a := range t.Attempts {
			if a.WorkOriginID == "" || a.Admission == nil {
				continue
			}
			ad := a.Admission
			if ad.WorkOriginID != a.WorkOriginID || ad.ReceiptID != a.ChildReceiptID || ad.Child.ConversationID == "" {
				return nil, invalid("artifact_transcript_admission", "The exact retained worker admission is malformed.")
			}
			if _, found, err := readDAGInvocation(ctx, s.conversations, ad.Producer, a.WorkOriginID, ""); err != nil || !found {
				if err != nil {
					return nil, err
				}
				return nil, invalid("artifact_transcript_chain", "The retained worker invocation chain does not match its Jobs attempt.")
			}
			operations, err := s.joinInvocationOperations(ctx, a.WorkOriginID)
			if err != nil {
				return nil, err
			}
			if len(operations) == 0 {
				return nil, invalid("artifact_transcript_missing", "The retained worker has no accepted invocation.")
			}
			for i, op := range operations {
				qualified, found, err := readDAGInvocation(ctx, s.conversations, ad.Producer, a.WorkOriginID, op)
				if err != nil {
					return nil, err
				}
				if !found || (i == 0 && qualified.Invocation.Accepted.ConversationID != ad.Child.ConversationID) {
					return nil, invalid("artifact_transcript_invocation", "A retained invocation is not qualified for its exact Jobs attempt.")
				}
				acc := qualified.Invocation.Accepted
				out = append(out, seam.RunTranscriptTarget{RunID: run, TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, OperationID: acc.OperationID,
					ConversationID: acc.ConversationID, StandingAgentID: acc.StandingAgentID, HeadID: acc.ConversationHeadID, Generation: acc.ExpectedConversationGeneration, Sequence: qualified.Invocation.Sequence})
			}
		}
	}
	return out, nil
}

// ValidateRunTranscriptTargetTx rechecks that a target coordinate is still
// one of the run's qualified transcript targets. The transaction is retired.
func (s *Store) ValidateRunTranscriptTargetTx(ctx context.Context, _ *ledger.WriteTx, target seam.RunTranscriptTarget) error {
	if target.RunID == "" || target.ConversationID == "" {
		return invalid("artifact_transcript_target", "The exact transcript target is incomplete.")
	}
	targets, err := s.ResolveRunTranscriptTargets(ctx, target.RunID)
	if err != nil {
		return err
	}
	for _, current := range targets {
		if current == target {
			return nil
		}
	}
	if target.AttemptID == "" {
		return invalid("artifact_transcript_parent_changed", "The exact retained parent transcript coordinate changed before export.")
	}
	return invalid("artifact_transcript_target_changed", "The exact qualified transcript target changed before export.")
}

var _ interface {
	ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error)
} = (*Store)(nil)
