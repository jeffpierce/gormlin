package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	CodeUnavailable   seam.Code = "ERR-JOBS-UNAVAILABLE"
	CodeOriginMissing seam.Code = "ERR-JOB-ORIGIN-MISSING"
)

// Error contains bounded tool-facing information; command/env bodies stay out.
type Error struct {
	Code    seam.Code
	Message string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Caller uses accepted host coordinates only. A fallback local-gui policy tag
// is not enough to impersonate a principal, endpoint or originating operation.
func Caller(ctx context.Context, call tools.ToolCall) (tools.ExecutionContext, seam.JobControlActor, tools.Origin, error) {
	var execution tools.ExecutionContext
	if ctx != nil {
		execution = tools.ExecutionContextFrom(ctx)
	}
	accepted := execution.AcceptedOrigin
	if accepted == nil || accepted.Kind == "" || execution.OperationID == "" || call.ID == "" {
		return execution, seam.JobControlActor{}, tools.Origin{}, &Error{CodeOriginMissing, "accepted job caller coordinates are unavailable"}
	}
	ep := accepted.Endpoint
	if ep.EndpointID == "" || ep.PrincipalID == "" || ep.HostID == "" || ep.Generation < 1 || accepted.ConversationID == "" {
		return execution, seam.JobControlActor{}, tools.Origin{}, &Error{CodeOriginMissing, "accepted job origin is incomplete"}
	}
	if accepted.Work == nil && (accepted.AttachmentID == "" || accepted.AttachmentRevision < 1) {
		return execution, seam.JobControlActor{}, tools.Origin{}, &Error{CodeOriginMissing, "accepted GUI job attachment is incomplete"}
	}
	if execution.ToolCallID != "" && execution.ToolCallID != call.ID {
		return execution, seam.JobControlActor{}, tools.Origin{}, &Error{seam.CodeJobConflict, "host tool call coordinate does not match dispatch"}
	}
	actor := seam.JobControlActor{Endpoint: ep, OperationID: execution.OperationID, ToolCallID: seam.OpaqueID(call.ID)}
	origin := tools.Origin{Kind: accepted.Kind, ID: string(accepted.AttachmentID)}
	if accepted.Kind == "work" && accepted.Work != nil {
		origin.ID = string(accepted.Work.WorkOriginID)
	}
	return execution, actor, origin, nil
}

// Producer is shared by background exec and Jobs ingress; no defaults mint a
// standing agent or upgrade a missing/foreign origin to trusted local GUI.
func Producer(ctx context.Context, call tools.ToolCall) (seam.JobProducer, tools.Origin, error) {
	execution, actor, origin, err := Caller(ctx, call)
	if err != nil {
		return seam.JobProducer{}, origin, err
	}
	if execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() {
		return seam.JobProducer{}, origin, &Error{CodeOriginMissing, "accepted standing agent or configuration revision is unavailable"}
	}
	accepted := *execution.AcceptedOrigin
	return seam.JobProducer{
		PrincipalID: actor.Endpoint.PrincipalID, HostID: actor.Endpoint.HostID, Kind: accepted.Kind,
		ConversationID: accepted.ConversationID, StandingAgentID: execution.StandingAgentID,
		OperationID: actor.OperationID, UsageAttemptID: execution.UsageAttemptID, ToolCallID: actor.ToolCallID,
		ConfigRevision: execution.ConfigRevision, Origin: &accepted,
	}, origin, nil
}

// CancelCommandID is stable for one host operation/tool-call pair. Target and
// revision are intentionally excluded: changed retry semantics must conflict.
func CancelCommandID(actor seam.JobControlActor) seam.OpaqueID {
	b, _ := json.Marshal([]string{"gormlin.jobs.cancel.v1", string(actor.OperationID), string(actor.ToolCallID)})
	sum := sha256.Sum256(b)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}
