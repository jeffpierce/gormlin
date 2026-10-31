package webmcp

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// admitAction is the name the ownership admission logs for a WebMCP call.
const admitAction = "webmcp_call"

// pageErrorResult is a page's own failure: the code, and the page's error name
// and message, framed as untrusted text.
type pageErrorResult struct {
	Code      seam.Code             `json:"code"`
	Tool      string                `json:"tool"`
	Origin    string                `json:"origin"`
	Error     seam.WebMCPPageError  `json:"error"`
	Consent   webmcp.ConsentSummary `json:"consent"`
	AuditID   seam.OpaqueID         `json:"audit_id"`
	ElapsedMS int64                 `json:"elapsed_ms"`
}

// call validates the call, takes the browser ownership admission, runs the tool
// on the page and frames what comes back.
func (f *Family) call(ctx context.Context, call tools.ToolCall, args arguments) (tools.ToolResult, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.AcceptedOrigin == nil || execution.OperationID == "" {
		return tools.ToolResult{}, &Error{Code: CodeDenied, Action: "call", Message: "accepted operation identity is unavailable"}
	}
	execution.ToolCallID = call.ID
	ctx = tools.WithExecutionContext(ctx, execution)

	prepared, err := f.Host.Prepare(ctx, webmcp.CallRequest{
		Tool: args.Tool, Input: args.Input, Expected: args.ExpectedContext,
		Caller: webmcp.Caller{OperationID: execution.OperationID, ConversationID: execution.AcceptedOrigin.ConversationID,
			StandingAgentID: execution.StandingAgentID, ToolCallID: call.ID},
	})
	if err != nil {
		return tools.ToolResult{}, err
	}
	ctx, err = f.AdmitMutation(ctx, admitAction)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: CodeDenied, Action: "call", Message: err.Error(), Cause: err}
	}
	ctx, stop := operationContext(ctx, execution.OperationDone)
	defer stop()

	res, err := f.Host.Execute(ctx, prepared)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if res.PageError != nil {
		return frameResult(ctx, "webmcp.call", pageErrorResult{Code: seam.CodeWebMCPPageError, Tool: res.Tool, Origin: res.Origin,
			Error: *res.PageError, Consent: res.Consent, AuditID: res.AuditID, ElapsedMS: res.ElapsedMS}, true)
	}
	return frameResult(ctx, "webmcp.call", res, false)
}

// operationContext ends the call's context when the agent operation ends, so a
// consent prompt or a page wait never outlives it.
func operationContext(ctx context.Context, done <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if done != nil {
		go func() {
			select {
			case <-done:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}
