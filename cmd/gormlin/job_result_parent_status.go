package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type jobResultParentStatusReader struct {
	conversations *conversation.Store
	dag           *dag.Store
}

func (r jobResultParentStatusReader) ReadJobResultParentStatus(ctx context.Context, parent seam.JobParent) (seam.JobResultParentStatus, error) {
	if r.conversations == nil {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "conversation_reader_unavailable"}, nil
	}
	_, err := r.conversations.ReadHistoricalConversationCoordinate(ctx, parent.Conversation.ConversationID)
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
			return seam.JobResultParentStatus{State: seam.JobResultParentConversationGone, EvidenceSource: "conversation_lookup", Cause: "conversation_missing"}, nil
		}
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "conversation_lookup_failed"}, err
	}
	if parent.ParentWorkOriginID == nil {
		// A primary chat (no work origin) never ends while the conversation
		// exists: the turn that launched the job finishing says nothing about
		// whether the operator still wants its result (Prime ruling 22:18 PT,
		// held_review B2). Only a missing conversation (above) ends it.
		return seam.JobResultParentStatus{State: seam.JobResultParentActive, EvidenceSource: "conversation_lookup",
			Cause: "primary_conversation_present"}, nil
	}
	origin := *parent.ParentWorkOriginID
	if r.dag != nil {
		status, found, err := r.dag.ReadJobResultDAGParent(ctx, origin)
		if err != nil {
			return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "dag_parent_lookup_failed", WorkOriginID: origin}, err
		}
		if found {
			return status, nil
		}
	}
	status, found, err := r.conversations.ReadJobResultChildParent(ctx, origin, parent.OperationID)
	if err != nil {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "child_parent_lookup_failed", WorkOriginID: origin}, err
	}
	if !found {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_work_owner_missing", WorkOriginID: origin}, nil
	}
	return status, nil
}
