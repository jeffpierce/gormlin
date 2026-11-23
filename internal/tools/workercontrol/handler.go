package workercontrol

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Control is implemented by the common host authority. This tool owns no live
// registry, provider handles, journal transactions, or replacement dispatch.
type Control = seam.LiveWorkerControl

type reply struct {
	Action               string                        `json:"action"`
	CommandID            seam.OpaqueID                 `json:"command_id,omitempty"`
	Target               *seam.LiveControlTarget       `json:"target,omitempty"`
	Command              *seam.LiveControlCommand      `json:"command,omitempty"`
	Disposition          string                        `json:"disposition,omitempty"`
	Receipts             *[]seam.LiveControlReceipt    `json:"receipts,omitempty"`
	Inspection           *seam.WorkerControlInspection `json:"inspection,omitempty"`
	RequestedOperationID seam.OpaqueID                 `json:"requested_operation_id,omitempty"`
	Error                *failure                      `json:"error,omitempty"`
}
type failure struct {
	Code                  seam.Code `json:"code"`
	Message               string    `json:"message"`
	Source                string    `json:"source,omitempty"`
	Cause                 string    `json:"cause,omitempty"`
	ReadOnly              bool      `json:"read_only"`
	PossibleControlEffect bool      `json:"possible_control_effect"`
}

func Handler(control Control) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if ctx == nil || control == nil {
			return tools.ToolResult{}, errors.New("worker_control authority unavailable")
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, err
		}
		p, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		actor, err := actorFrom(ctx, call)
		if err != nil {
			return tools.ToolResult{}, err
		}
		out := reply{Action: p.Action}
		switch p.Action {
		case "query":
			out.RequestedOperationID = p.OperationID
			if inspector, ok := control.(seam.WorkerControlInspector); ok {
				var inspection seam.WorkerControlInspection
				inspection, err = inspector.InspectWorkerControl(ctx, actor, p.OperationID)
				if err == nil {
					out.Inspection, out.Target = &inspection, inspection.Target
				}
				break
			}
			var target seam.LiveControlTarget
			target, err = control.QueryLiveControl(ctx, actor, p.OperationID)
			if err == nil {
				out.Target = &target
			}
		case "read":
			out.CommandID = p.CommandID
			var command seam.LiveControlCommand
			command, err = control.ReadLiveControl(ctx, actor, p.CommandID)
			if command.CommandID != "" {
				out.Command = &command
			}
		case "history":
			limit := seam.LiveControlMaxHistory
			if p.Limit != nil {
				limit = *p.Limit
			}
			var receipts []seam.LiveControlReceipt
			receipts, err = control.LiveControlHistory(ctx, actor, seam.LiveControlHistoryQuery{
				OperationID: p.OperationID, UsageAttemptID: p.UsageAttemptID, Limit: limit})
			if err == nil {
				if receipts == nil {
					receipts = []seam.LiveControlReceipt{}
				}
				out.Receipts = &receipts
			}
		default:
			out.CommandID = commandID()
			var command seam.LiveControlCommand
			command, err = control.ControlLive(ctx, seam.LiveControlBegin{CommandID: out.CommandID, Actor: actor,
				Target: seam.LiveControlTarget{OperationID: p.OperationID}, Action: seam.LiveControlAction(p.Action),
				Text: p.Text, JobID: p.JobID, WaiterID: p.WaiterID, Mode: p.Mode})
			// A settlement error can follow an issued effect. Retain the returned
			// command alongside the error, so the caller can read rather than retry.
			if command.CommandID != "" {
				out.Command = &command
				if command.Result != nil {
					out.Disposition = command.Result.Disposition
				}
			}
		}
		if err != nil {
			out.Error = serviceFailure(p.Action, err)
		}
		result, encodeErr := tools.JSONResult(out)
		if encodeErr != nil {
			return tools.ToolResult{}, encodeErr
		}
		result.IsError = err != nil
		return result, nil
	}
}

func serviceFailure(action string, err error) *failure {
	code := seam.Code("ERR-WORKER-CONTROL-UNAVAILABLE")
	var value seam.TypedError
	var pointer *seam.TypedError
	var typed *seam.TypedError
	if errors.As(err, &value) && value.Code != "" {
		code = value.Code
		typed = &value
	} else if errors.As(err, &pointer) && pointer != nil && pointer.Code != "" {
		code = pointer.Code
		typed = pointer
	}
	readOnly := action == "query" || action == "read" || action == "history"
	out := &failure{Code: code, ReadOnly: readOnly, PossibleControlEffect: !readOnly,
		Message: "The control did not complete, and it may have taken effect. Use read with the command_id to see what was recorded."}
	if readOnly {
		out.Message = "The retained worker state could not be read. This read-only request issued no control action."
	}
	if typed != nil {
		out.Source, out.Cause = typed.UnderlyingCause.Source, typed.UnderlyingCause.Type
		if typed.Message != "" {
			out.Message = typed.Message
		}
	}
	return out
}
