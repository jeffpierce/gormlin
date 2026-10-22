package workerrecovery

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type result struct {
	Action    string                    `json:"action"`
	CommandID seam.OpaqueID             `json:"command_id,omitempty"`
	Reply     *seam.WorkerRecoveryReply `json:"reply,omitempty"`
	Error     *failure                  `json:"error,omitempty"`
}

// Handler is the host ingress. It accepts no actor or command coordinates from
// model arguments; all such authority is derived from ExecutionContext.
func Handler(recovery seam.WorkerRecovery) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if ctx == nil || recovery == nil {
			return tools.ToolResult{}, errors.New("worker_recovery authority unavailable")
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, err
		}
		if call.Name != ToolName {
			return tools.ToolResult{}, errors.New("worker_recovery call name is not exact")
		}
		canonical, err := seam.CanonicalWorkerRecoveryArguments(call.Arguments)
		if err != nil {
			return invalidRecoveryArguments(err)
		}
		request, err := seam.DecodeWorkerRecoveryRequest(canonical)
		if err != nil {
			return tools.ToolResult{}, err
		}
		actor, err := actorFrom(ctx, call.ID)
		if err != nil {
			return tools.ToolResult{}, err
		}
		invocation := seam.WorkerRecoveryInvocation{Actor: actor, Call: seam.ToolCall{
			ID: seam.OpaqueID(call.ID), Name: call.Name, Arguments: canonical, Index: call.Index,
		}}
		reply, err := recovery.RecoverWorker(ctx, invocation)
		out := result{Action: request.Action, CommandID: seam.WorkerRecoveryCommandID(invocation), Reply: &reply}
		if err != nil {
			out.Error = recoveryFailure(err)
		}
		encoded, encodeErr := tools.JSONResult(out)
		if encodeErr != nil {
			return tools.ToolResult{}, encodeErr
		}
		encoded.IsError = err != nil
		return encoded, nil
	}
}

func actorFrom(ctx context.Context, callID string) (seam.LiveControlActor, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != callID || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() || execution.AcceptedOrigin == nil {
		return seam.LiveControlActor{}, errors.New("accepted worker_recovery caller provenance is missing")
	}
	origin := *execution.AcceptedOrigin
	if origin.Work != nil {
		work := *origin.Work
		origin.Work = &work
	}
	var principal seam.OpaqueID
	switch origin.Kind {
	case "local-gui":
		if origin.Work != nil {
			return seam.LiveControlActor{}, errors.New("worker_recovery origin is inconsistent")
		}
		principal = origin.Endpoint.PrincipalID
	case "work":
		if origin.Work == nil {
			return seam.LiveControlActor{}, errors.New("accepted worker_recovery work origin is missing")
		}
		principal = origin.Work.Producer.PrincipalID
	default:
		return seam.LiveControlActor{}, errors.New("worker_recovery requires accepted local-gui or work origin")
	}
	if principal == "" {
		return seam.LiveControlActor{}, errors.New("accepted worker_recovery principal is missing")
	}
	return seam.LiveControlActor{PrincipalID: principal, OperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, StandingAgentID: execution.StandingAgentID,
		ConfigRevision: execution.ConfigRevision, Origin: origin}, nil
}

func recoveryFailure(err error) *failure {
	out := &failure{Code: "ERR-WORKER-RECOVERY-UNAVAILABLE", Message: "The recovery authority could not finish this request. Preserve any returned receipt and inspect the source operation; an error does not prove no effect."}
	var value seam.TypedError
	var pointer *seam.TypedError
	if errors.As(err, &value) && value.Code != "" {
		out.Code = string(value.Code)
		out.Message = value.Message
	} else if errors.As(err, &pointer) && pointer != nil && pointer.Code != "" {
		out.Code = string(pointer.Code)
		out.Message = pointer.Message
	}
	return out
}

func invalidRecoveryArguments(err error) (tools.ToolResult, error) {
	out, encodeErr := tools.JSONResult(result{Error: &failure{Code: "ERR-WORKER-RECOVERY-INVALID", Message: err.Error()}})
	out.IsError = true
	return out, encodeErr
}
