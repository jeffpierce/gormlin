package webmcp

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Prepare validates one call against the active tab's registry entry and binds
// it to the entry's live context. It changes nothing and waits
// for nothing but the page check; the tool family runs it before browser
// mutation admission so a call that cannot work never takes the input lease.
func (s *Service) Prepare(ctx context.Context, req CallRequest) (Prepared, error) {
	if n := units(req.Tool); n < 1 || n > seam.WebMCPMaxToolNameUnits || hasControl(req.Tool) {
		return Prepared{}, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+"tool", "")
	}
	tab, ok := s.selectedTab(ctx)
	if !ok {
		return Prepared{}, fail(seam.CodeWebMCPUnavailable, seam.WebMCPCauseNoActiveTab, "")
	}
	s.mu.Lock()
	e, found := s.entryFor(tab.Handle)
	if !found || e.state == seam.WebMCPRegistryNone {
		_, _, cause := s.noneView(tab.URL, e)
		s.mu.Unlock()
		return Prepared{}, fail(seam.CodeWebMCPUnavailable, cause, "")
	}
	if cause := e.unavailableCause(); cause != "" {
		s.mu.Unlock()
		return Prepared{}, fail(seam.CodeWebMCPUnavailable, cause, "")
	}
	if req.Expected != nil && *req.Expected != e.context {
		s.mu.Unlock()
		return Prepared{}, fail(seam.CodeWebMCPStaleContext, seam.WebMCPCauseExpectedContext, "")
	}
	rec := e.find(req.Tool)
	if rec == nil {
		count := len(e.tools)
		s.mu.Unlock()
		return Prepared{}, fail(seam.CodeWebMCPUnknownTool, seam.WebMCPCauseNotRegistered, fmt.Sprintf("%d tools registered on this tab", count))
	}
	prepared := Prepared{
		progress: req.Progress,
		caller:   req.Caller, handle: tab.Handle, tabID: tab.TabID, context: e.context, origin: e.origin,
		url: s.redactURL(e.frameURL), frameURL: e.frameURL, tool: *rec, private: tab.Private,
	}
	s.mu.Unlock()
	if err := checkPage(ctx, prepared.frameURL); err != nil {
		return Prepared{}, err
	}

	input, werr := checkInput(req.Input, rec.tool.InputSchema)
	if werr != nil {
		return Prepared{}, werr
	}
	prepared.input = input
	s.log.Debug("webmcp.call.prepared", "operation_id", req.Caller.OperationID, "tool_call_id", req.Caller.ToolCallID,
		"handle", tab.Handle, "context_id", prepared.context.ContextID, "input_bytes", len(input))
	return prepared, nil
}
