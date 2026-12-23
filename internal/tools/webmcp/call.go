package webmcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// pageErrorResult is a page's own failure: the code and the page's error name
// and message, framed as untrusted text. The host-authored audit block is
// printed outside the frame.
type pageErrorResult struct {
	Code  seam.Code            `json:"code"`
	Error seam.WebMCPPageError `json:"error"`
}

// hostFailure is a host-authored refusal. It holds no page text.
type hostFailure struct {
	Code            seam.Code           `json:"code"`
	Cause           string              `json:"cause"`
	Detail          string              `json:"detail,omitempty"`
	Delivery        seam.WebMCPDelivery `json:"delivery"`
	EffectUncertain bool                `json:"effect_uncertain"`
}

// call validates the call, runs the tool on the page and frames what comes
// back. A WebMCP call invokes a page JavaScript function and simulates no
// input, so it does not take the browser input-ownership lease: the operator's
// own input stays enabled (they answer the page's requestUserInteraction and
// press the submit button of a form it filled). The host service still binds
// the active tab and document context and allows one call per tab. pageText
// tells a result that holds what the page wrote from a host-authored one.
func (f *Family) call(ctx context.Context, call tools.ToolCall, args arguments) (result tools.ToolResult, pageText bool, err error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.AcceptedOrigin == nil {
		return tools.ToolResult{}, false, &Error{Code: CodeDenied, Action: "call", Message: "accepted operation identity is unavailable"}
	}
	execution.ToolCallID = call.ID
	ctx = tools.WithExecutionContext(ctx, execution)
	if ok, cause := f.AgentsMayAct(); !ok {
		return tools.ToolResult{}, false, &Error{Code: CodeDenied, Action: "call",
			Message: "the operator holds the browser (" + cause + "); a site tool runs only after they choose Allow agent"}
	}
	var snapshot atomic.Pointer[webmcp.Audit]
	snapshot.Store(&webmcp.Audit{Delivery: seam.WebMCPDeliveryNotStarted, Outcome: seam.WebMCPOutcomeCancelled,
		Code: seam.CodeWebMCPCancelled, Cause: seam.WebMCPCauseOperationCancelled})
	tools.SetStopResult(ctx, func(cause error) tools.ToolResult { return stopResult(ctx, *snapshot.Load(), cause) })

	prepared, err := f.Host.Prepare(ctx, webmcp.CallRequest{
		Progress: func(audit webmcp.Audit) { snapshot.Store(&audit) },
		Tool:     args.Tool, Input: args.Input, Expected: args.ExpectedContext,
		Caller: webmcp.Caller{OperationID: execution.OperationID, ConversationID: execution.AcceptedOrigin.ConversationID,
			StandingAgentID: execution.StandingAgentID, ToolCallID: call.ID},
	})
	if err != nil {
		return tools.ToolResult{}, false, err
	}
	ctx, stop := operationContext(ctx, execution.OperationDone)
	defer stop()

	res, err := f.Host.Execute(ctx, prepared)
	var failed *webmcp.CallFailure
	if errors.As(err, &failed) {
		result, err = frameCall(ctx, failed.Audit, hostFailure{Code: failed.Err.Code, Cause: failed.Err.Cause, Detail: failed.Err.Detail,
			Delivery: failed.Err.Delivery, EffectUncertain: failed.Err.EffectUncertain}, true, false)
		return result, false, err
	}
	if err != nil {
		return tools.ToolResult{}, false, err
	}
	if res.PageError != nil {
		result, err = frameCall(ctx, res.Audit, pageErrorResult{Code: seam.CodeWebMCPPageError, Error: *res.PageError}, true, true)
		return result, true, err
	}
	result, err = frameCall(ctx, res.Audit, res, false, true)
	return result, true, err
}

// frameCall prints the host-authored audit block, then the body. Only a body
// that holds page text (a result or a page error) goes inside the untrusted
// frame; a host failure is host-authored and is printed plainly.
func frameCall(ctx context.Context, audit webmcp.Audit, body any, isError, pageText bool) (tools.ToolResult, error) {
	raw, err := json.Marshal(audit)
	if err != nil {
		return tools.ToolResult{}, err
	}
	auditText := "webmcp host audit (host-authored): " + string(raw)
	var res tools.ToolResult
	if pageText {
		res, err = frameResult(ctx, "webmcp.call", body, isError)
	} else {
		res, err = plainResult(body, isError)
	}
	if err != nil {
		return tools.ToolResult{}, err
	}
	res.Content = auditText + "\n" + res.Content
	res.Blocks = append([]tools.Block{{Type: tools.BlockTypeText, Text: auditText}}, res.Blocks...)
	metadata, err := json.Marshal(map[string]any{"source": "webmcp", "tool_call_id": tools.ExecutionContextFrom(ctx).ToolCallID,
		"call_id": audit.CallID, "delivery": audit.Delivery, "effect_uncertain": audit.EffectUncertain,
		"settlement_observed": audit.SettlementObserved,
		"outcome":             audit.Outcome, "code": audit.Code, "cause": audit.Cause, "is_error": isError})
	if err != nil {
		return tools.ToolResult{}, err
	}
	content := seam.Content{}
	for _, block := range res.Blocks {
		content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: block.Text,
			Data: append(json.RawMessage(nil), block.Data...)})
	}
	res.ToolCallID = tools.ExecutionContextFrom(ctx).ToolCallID
	res.Canonical = &seam.ToolResult{ToolCallID: seam.OpaqueID(res.ToolCallID), Content: content, IsError: isError, Metadata: metadata}
	res.Failure = auditFailure(audit)
	if host, ok := body.(hostFailure); ok {
		res.Failure = withHostDetail(res.Failure, host.Detail)
	}
	recordAudit(diag.UnitFrom(ctx), audit)
	return res, nil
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

// stopResult is a Stopped or interrupted call's result, from the last audit
// the host reported. If the tab went private meanwhile the model reads only
// the refusal, but the call's unit event still carries what delivery got as
// far as (auditFailure).
func stopResult(ctx context.Context, audit webmcp.Audit, cause error) tools.ToolResult {
	audit.Code, audit.Cause, audit.Outcome = seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, seam.WebMCPOutcomeCancelled
	if !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
		audit.Code, audit.Cause, audit.Outcome = seam.CodeWebMCPUnavailable, seam.WebMCPCauseHostInterrupted, seam.WebMCPOutcomeHostError
		if audit.Delivery == seam.WebMCPDeliveryNotStarted {
			audit.Outcome = seam.WebMCPOutcomeRefused
		}
		if audit.EffectUncertain {
			audit.Outcome = seam.WebMCPOutcomeEffectUncertain
		}
	}
	if err := webmcp.CheckSelectedTab(ctx); err != nil {
		result := tools.TextResult(err.Error())
		result.IsError, result.Failure = true, auditFailure(audit)
		recordAudit(diag.UnitFrom(ctx), audit)
		return result
	}
	res, _ := frameCall(ctx, audit, hostFailure{Code: audit.Code, Cause: audit.Cause,
		Delivery: audit.Delivery, EffectUncertain: audit.EffectUncertain}, true, false)
	return res
}
