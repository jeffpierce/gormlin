package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveRunTranscriptTargets lists the run's transcripts: its parent
// conversation (and context-rollover successors) and each admitted worker's
// accepted invocations. A worker whose invocations are not in this process,
// or not readable, is listed by the child conversation its admission names.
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
			if a.WorkOriginID == "" || a.Admission == nil || a.Admission.Child.ConversationID == "" {
				continue
			}
			ad := a.Admission
			child := seam.RunTranscriptTarget{RunID: run, TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID,
				ConversationID: ad.Child.ConversationID, StandingAgentID: ad.Child.StandingAgentID, HeadID: ad.Child.HeadID, Generation: ad.Child.Generation}
			_, found, err := readDAGInvocation(ctx, s.conversations, ad.Producer, a.WorkOriginID, "")
			if err != nil {
				return nil, err
			}
			if !found {
				out = append(out, child)
				continue
			}
			operations, err := s.joinInvocationOperations(ctx, a.WorkOriginID)
			if err != nil {
				return nil, err
			}
			listed := false
			for _, op := range operations {
				qualified, found, err := readDAGInvocation(ctx, s.conversations, ad.Producer, a.WorkOriginID, op)
				if err != nil {
					return nil, err
				}
				if !found {
					continue
				}
				acc := qualified.Invocation.Accepted
				out = append(out, seam.RunTranscriptTarget{RunID: run, TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, OperationID: acc.OperationID,
					ConversationID: acc.ConversationID, StandingAgentID: acc.StandingAgentID, HeadID: acc.ConversationHeadID, Generation: acc.ExpectedConversationGeneration, Sequence: qualified.Invocation.Sequence})
				listed = true
			}
			if !listed {
				out = append(out, child)
			}
		}
	}
	return out, nil
}

var _ interface {
	ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error)
} = (*Store)(nil)
