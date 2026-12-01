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
		status, err := r.conversations.ReadJobResultParentOperationStatus(ctx, parent.OperationID)
		if err != nil {
			return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_operation_status_failed"}, err
		}
		return status, nil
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
