package seam

import (
	"context"
	"time"
)

type JobResultParentState string

const (
	JobResultParentActive           JobResultParentState = "active"
	JobResultParentEnded            JobResultParentState = "ended"
	JobResultParentConversationGone JobResultParentState = "conversation_gone"
	JobResultParentUnreadable       JobResultParentState = "unreadable"
)

type JobResultParentStatus struct {
	State          JobResultParentState `json:"state"`
	EvidenceSource string               `json:"evidence_source,omitempty"`
	Cause          string               `json:"cause,omitempty"`
	WorkOriginID   OpaqueID             `json:"work_origin_id,omitempty"`
	RunID          OpaqueID             `json:"run_id,omitempty"`
	TaskID         OpaqueID             `json:"task_id,omitempty"`
	AttemptID      OpaqueID             `json:"attempt_id,omitempty"`
}

type JobResultParentStatusReader interface {
	ReadJobResultParentStatus(context.Context, JobParent) (JobResultParentStatus, error)
}

type JobResultManualInbox interface {
	DeliverHeldJobResult(context.Context, JobResultOutboxRecord, OpaqueID) (InboxItem, error)
}

type JobResultResolutionChoice string

const (
	JobResultChoiceDeliver JobResultResolutionChoice = "deliver"
	JobResultChoiceDismiss JobResultResolutionChoice = "dismiss"
)

type JobResultResolutionState string

const (
	JobResultResolutionPrepared JobResultResolutionState = "prepared"
	JobResultResolutionSettled  JobResultResolutionState = "settled"
)

type JobResultResolution struct {
	Choice            JobResultResolutionChoice `json:"choice"`
	Actor             string                    `json:"actor"`
	State             JobResultResolutionState  `json:"state"`
	Cause             string                    `json:"cause,omitempty"`
	InboxItemID       OpaqueID                  `json:"inbox_item_id,omitempty"`
	DuplicateAccepted bool                      `json:"duplicate_accepted,omitempty"`
	CreatedAt         time.Time                 `json:"created_at"`
	ResolvedAt        time.Time                 `json:"resolved_at,omitempty"`
}

type HeldJobResultSummary struct {
	JobID                OpaqueID              `json:"job_id"`
	ResultID             OpaqueID              `json:"result_id"`
	ParentConversationID OpaqueID              `json:"parent_conversation_id"`
	ParentOperationID    OpaqueID              `json:"parent_operation_id"`
	ParentWorkOriginID   OpaqueID              `json:"parent_work_origin_id,omitempty"`
	HeldCause            string                `json:"held_cause"`
	ParentStatus         JobResultParentStatus `json:"parent_status"`
}

type HeldJobResultList struct {
	Results []HeldJobResultSummary `json:"results"`
}

type HeldJobResultResolveCommand struct {
	ResultID       OpaqueID                  `json:"result_id"`
	Choice         JobResultResolutionChoice `json:"choice"`
	Actor          string                    `json:"-"`
	PrincipalID    OpaqueID                  `json:"-"`
	OwnerMachineID string                    `json:"-"`
}

type HeldJobResultResolveReply struct {
	ResultID             OpaqueID                  `json:"result_id"`
	JobID                OpaqueID                  `json:"job_id"`
	ParentConversationID OpaqueID                  `json:"parent_conversation_id"`
	ParentOperationID    OpaqueID                  `json:"parent_operation_id"`
	ParentWorkOriginID   OpaqueID                  `json:"parent_work_origin_id,omitempty"`
	Choice               JobResultResolutionChoice `json:"choice"`
	Actor                string                    `json:"actor"`
	Disposition          string                    `json:"disposition"`
	InboxItemID          OpaqueID                  `json:"inbox_item_id,omitempty"`
	DuplicateAccepted    bool                      `json:"duplicate_accepted,omitempty"`
}

type HeldJobResultResolutionStore interface {
	ListHeldJobResults(context.Context, OpaqueID, string) (HeldJobResultList, error)
	ResolveHeldJobResult(context.Context, HeldJobResultResolveCommand) (HeldJobResultResolveReply, error)
}

type HeldJobResultController interface {
	ListHeldJobResults(context.Context, JobControlActor) (HeldJobResultList, error)
	ResolveHeldJobResult(context.Context, JobControlActor, HeldJobResultResolveCommand) (HeldJobResultResolveReply, error)
}
