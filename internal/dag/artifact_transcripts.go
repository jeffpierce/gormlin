package dag

import (
	"context"
	"errors"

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
	lineage, err := s.conversations.ArtifactTranscriptLineage(ctx, doc.Parent)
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
			if ad.WorkOriginID != a.WorkOriginID || ad.Child.ConversationID == "" {
				return nil, invalid("artifact_transcript_admission", "The exact retained worker admission is malformed.")
			}
			_, found, err := readDAGInvocation(ctx, s.conversations, ad.Producer, a.WorkOriginID, "")
			if err != nil {
				return nil, err
			}
			if !found {
				// Invocation chains live in the host process; a worker of an
				// earlier run is exported from the child conversation its
				// admission names.
				out = append(out, seam.RunTranscriptTarget{RunID: run, TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID,
					ConversationID: ad.Child.ConversationID, StandingAgentID: ad.Child.StandingAgentID, HeadID: ad.Child.HeadID, Generation: ad.Child.Generation})
				continue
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

// ValidateRunTranscriptTarget rechecks that a target coordinate is still
// one of the run's qualified transcript targets.
func (s *Store) ValidateRunTranscriptTarget(ctx context.Context, target seam.RunTranscriptTarget) error {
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
		return invalid(CauseTranscriptParentChanged, "The exact retained parent transcript coordinate changed before export.")
	}
	return invalid(CauseTranscriptTargetChanged, "The exact qualified transcript target changed before export.")
}

// The two causes ValidateRunTranscriptTarget returns when the run's transcript
// coordinate moved between resolving it and exporting it: the parent
// conversation advanced, or a worker accepted another invocation.
const (
	CauseTranscriptParentChanged = "artifact_transcript_parent_changed"
	CauseTranscriptTargetChanged = "artifact_transcript_target_changed"
)

// TranscriptTargetMoved reports whether err is one of those two causes. Every
// later resolve reads the moved coordinate afresh, so the export is not lost.
func TranscriptTargetMoved(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/dag" &&
		(typed.UnderlyingCause.Type == CauseTranscriptParentChanged || typed.UnderlyingCause.Type == CauseTranscriptTargetChanged)
}

var _ interface {
	ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error)
} = (*Store)(nil)
