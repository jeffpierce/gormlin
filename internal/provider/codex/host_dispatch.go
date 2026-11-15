package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"time"
)

// Transport buffering is backpressure, never an execution/admission limit.
const hostDispatchBuffer = 8

type hostCallState struct {
	call       seam.ToolCall
	requestKey string
	replies    []func(*hostCallCompletion, error)
	response   *hostCallCompletion
}
type hostCallCompletion struct {
	canonical     seam.ToolResult
	provider      seam.ToolResult
	providerError error
	requestKey    string
	dynamic       *dynamicToolResponse
}
type hostCallDone struct {
	id     string
	result seam.ToolResult
	err    error
	cause  string
}

// Mutable coordination belongs only to awaitTurn. Workers return results on
// done; they never emit streams, write provider replies, or access calls.
type hostDispatch struct {
	ctx         context.Context
	cancel      context.CancelFunc
	control     *seam.HostToolControl
	session     *seam.ProviderSession
	log         *slog.Logger
	allowed     map[string]bool
	calls       map[string]*hostCallState
	closed      chan struct{}
	done        chan hostCallDone
	mcpCalls    chan hostMCPCall
	mcpIntents  *hostMCPIntentQueue
	ownMCPItems map[string]bool
	inFlight    int
}

func newHostDispatch(ctx context.Context, req seam.DispatchRequest, session *seam.ProviderSession, log *slog.Logger) *hostDispatch {
	ctx, cancel := context.WithCancel(ctx)
	h := &hostDispatch{ctx: ctx, cancel: cancel, control: req.HostTools, session: session, log: log, allowed: map[string]bool{}, calls: map[string]*hostCallState{}, closed: make(chan struct{}), done: make(chan hostCallDone, hostDispatchBuffer), mcpCalls: make(chan hostMCPCall, hostDispatchBuffer), mcpIntents: newHostMCPIntentQueue(), ownMCPItems: map[string]bool{}}
	if req.HostTools != nil {
		for _, d := range req.HostTools.Definitions {
			h.allowed[d.Name] = true
		}
	}
	return h
}
func (h *hostDispatch) close() {
	close(h.closed)
	h.cancel()
	h.cancelPendingMCPIntents(fmt.Errorf("host turn closed"))
	for {
		select {
		case request := <-h.mcpCalls:
			if request.reply != nil {
				request.reply(nil, fmt.Errorf("host turn closed"))
			}
		default:
			goto pendingDrained
		}
	}
pendingDrained:
	for id, c := range h.calls {
		if c.response == nil {
			h.log.Warn("codex: host tool unfinished at turn exit", "receipt", true, "call_id", id, "tool", c.call.Name, "result", "incomplete", "effect", "tool call abandoned; waiting callers released with an error")
			for _, reply := range c.replies {
				reply(nil, fmt.Errorf("host turn closed"))
			}
		}
	}
}
func (h *hostDispatch) execute(call seam.ToolCall, requestCtx context.Context) {
	done := hostCallDone{id: string(call.ID)}
	started := time.Now()
	defer func() {
		if recover() != nil {
			done.err = fmt.Errorf("host tool executor panicked")
		}
		elapsed := time.Since(started).Milliseconds()
		done.result.ToolCallID = call.ID
		done.result.DurationMS = &elapsed
		// Preserve available results while draining cancellation; after closure
		// no worker may remain blocked on an abandoned dispatch.
		select {
		case h.done <- done:
		case <-h.closed:
		}
	}()
	ctx, cancelBase := context.WithCancel(h.ctx)
	stopRequest := func() bool { return false }
	if requestCtx != nil {
		stopRequest = context.AfterFunc(requestCtx, cancelBase)
		if requestCtx.Err() != nil {
			cancelBase()
		}
	}
	defer func() { stopRequest(); cancelBase() }()
	// Only the accepted operation and actual caller own cancellation.
	hostDeadline := false
	if ctx.Err() != nil {
		done.err = ctx.Err()
		done.cause = hostCallCauseWithRequest(h.ctx, requestCtx, ctx, hostDeadline)
		return
	}
	done.result, done.err = h.control.Execute(ctx, call)
	done.cause = observedHostCallCauseWithRequest(done, h.ctx, requestCtx, ctx, hostDeadline)
}

func hostCallCauseWithRequest(dispatchCtx, requestCtx, callCtx context.Context, hostDeadline bool) string {
	if dispatchCtx.Err() != nil {
		if errors.Is(dispatchCtx.Err(), context.DeadlineExceeded) {
			return "dispatch_deadline_exceeded"
		}
		return "dispatch_cancelled"
	}
	if requestCtx != nil && requestCtx.Err() != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return "mcp_request_deadline_exceeded"
		}
		return "mcp_request_cancelled"
	}
	if hostDeadline && errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return "host_deadline_exceeded"
	}
	return "execution_failed"
}

func observedHostCallCause(done hostCallDone, dispatchCtx, callCtx context.Context, hostDeadline bool) string {
	return observedHostCallCauseWithRequest(done, dispatchCtx, nil, callCtx, hostDeadline)
}

func observedHostCallCauseWithRequest(done hostCallDone, dispatchCtx, requestCtx, callCtx context.Context, hostDeadline bool) string {
	// A complete retained remote response is an observed outcome, including
	// isError. A deadline racing its delivery does not explain that response.
	if done.err == nil && done.result.OriginalResult != nil {
		return ""
	}
	if dispatchCtx.Err() != nil || (requestCtx != nil && requestCtx.Err() != nil) || callCtx.Err() != nil {
		if done.err != nil || done.result.IsError {
			return hostCallCauseWithRequest(dispatchCtx, requestCtx, callCtx, hostDeadline)
		}
		return ""
	}
	if done.err != nil {
		return "execution_failed"
	}
	return ""
}

func (h *hostDispatch) complete(a *Adapter, done hostCallDone, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) error {
	c := h.calls[done.id]
	if c == nil || c.response != nil {
		return fmt.Errorf("codex: host completion identity conflict")
	}
	if done.err != nil {
		message := "Host tool execution failed."
		switch done.cause {
		case "host_deadline_exceeded":
			message = "Host tool call exceeded its deadline."
		case "dispatch_deadline_exceeded":
			message = "Host tool call ended because the accepted operation deadline expired."
		case "dispatch_cancelled":
			message = "Host tool call was cancelled with the accepted operation."
		case "mcp_request_cancelled":
			message = "Host MCP caller cancelled this request."
		case "mcp_request_deadline_exceeded":
			message = "Host MCP request context expired before completion."
		}
		done.result.Content = seam.TextContent(message)
		done.result.IsError = true
	}
	canonical, canonicalErr := json.Marshal(done.result)
	if canonicalErr != nil || len(canonical) > 4*1024*1024 {
		done.result.Content = seam.TextContent("Host tool finished, but its result exceeded the 4 MiB native result limit. Output is unavailable; effects may have occurred, so do not repeat the call blindly.")
		done.result.IsError = true
	}
	// Retain the canonical object references before reading any image bytes for
	// the provider reply. Hydration can never become journal or transcript data.
	if err := a.emitToolCompleted(sink, seq, messageID, done.result, &done.id, nativeCompletedDelta(done.result)); err != nil {
		return err
	}
	completion := &hostCallCompletion{canonical: done.result, provider: done.result}
	if done.err == nil && h.control != nil && h.control.HydrateImages != nil && hostResultNeedsAttachmentHydration(done.result) {
		if h.ctx.Err() != nil {
			h.log.Info("codex: host tool attachment hydration skipped", "receipt", true,
				"call_id", done.id, "tool", c.call.Name, "cause_type", hostHydrationCancelCause(h.ctx))
		} else if hydrated, hydrateErr := h.control.HydrateImages(h.ctx, done.result); hydrateErr == nil {
			completion.provider = hydrated
		} else if h.ctx.Err() != nil && (errors.Is(h.ctx.Err(), context.Canceled) || errors.Is(h.ctx.Err(), context.DeadlineExceeded)) {
			h.log.Info("codex: host tool attachment hydration skipped", "receipt", true,
				"call_id", done.id, "tool", c.call.Name, "cause_type", hostHydrationCancelCause(h.ctx))
		} else {
			completion.providerError = hydrateErr
			cause, level := "attachment_object_unavailable", slog.LevelWarn
			if errors.Is(hydrateErr, context.Canceled) {
				cause, level = "cancelled", slog.LevelInfo
			} else if errors.Is(hydrateErr, context.DeadlineExceeded) {
				cause = "deadline"
			}
			h.log.Log(context.Background(), level, "codex: host tool attachment hydration failed", "receipt", true,
				"call_id", done.id, "tool", c.call.Name, "cause_type", cause, "effect", "image reply replaced by a failure notice")
		}
	}
	reply := hostToolResponse(completion.provider)
	if completion.providerError != nil {
		reply = failedDynamicImageReply()
	}
	preparedImages := countDynamicReplyImages(reply)
	reply = fitHostReply(h.ctx, h.log, done.id, c.call.Name, reply)
	raw, err := json.Marshal(reply)
	sizeLimited := err != nil || len(raw) > maxDynamicReplyBytes
	if sizeLimited {
		// Keep the canonical result intact for the operator and transcript. The
		// provider receives a bounded explanation instead of an oversized image.
		reply = dynamicToolResponse{Success: false, ContentItems: []dynamicToolContent{hostReplyText("The tool ran, but its result (images included) stayed larger than Codex's 4 MB tool-reply limit even after Gormlin shrank the images, so it was withheld from you. The operator still sees the full result; ask them what it showed.")}}
	}
	completion.dynamic = &reply
	if canonicalImages, imageBytes := hostResultImageStats(done.result); canonicalImages > 0 {
		logHostImageReply(h.log, done.id, c.call.Name, canonicalImages, imageBytes, preparedImages, countDynamicReplyImages(reply), h.control != nil && h.control.HydrateImages != nil, sizeLimited)
	}
	completion.requestKey = c.requestKey
	c.response = completion
	h.inFlight--
	var duration any
	if done.result.DurationMS != nil {
		duration = *done.result.DurationMS
	}
	h.log.Info("codex: host tool completed", "receipt", true, "thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID, "call_id", done.id, "tool", c.call.Name, "duration_ms", duration, "is_error", done.result.IsError, "cause_type", done.cause)
	for _, respond := range c.replies {
		respond(completion, nil)
	}
	c.replies = nil
	if done.result.EndTurn && !done.result.IsError {
		// The plan tool ends the turn. Codex runs its own tool loop, so ask it
		// to interrupt the turn now that the tool reply has been delivered.
		h.log.Info("codex: host tool ended the turn, interrupting", "receipt", true, "thread_id", h.session.ProviderSessionID,
			"turn_id", h.session.ProviderTurnID, "call_id", done.id, "tool", c.call.Name)
		if err := a.requestInterrupt(h.log, h.session); err != nil {
			h.log.Warn("codex: turn/interrupt after turn-ending tool failed", "call_id", done.id, "tool", c.call.Name, "err", err, "effect", "Codex may keep running the interrupted turn")
		}
	}
	return nil
}

// Host results are observed directly, so provider lifecycle echoes must not
// produce duplicate canonical blocks. Only qualified dynamic items get here.
func (h *hostDispatch) observe(msg InboundMessage) bool {
	if msg.Method != notifyItemStarted && msg.Method != notifyItemCompleted {
		return false
	}
	var p struct {
		Item struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"item"`
	}
	if json.Unmarshal(msg.Params, &p) != nil || p.Item.Type != "dynamicToolCall" {
		return false
	}
	if p.Item.ID == "" || len(p.Item.ID) > 256 || !oneOf(p.Item.Status, "inProgress", "completed", "failed") {
		h.log.Warn("codex: dynamic tool lifecycle unqualified", "cause_type", "invalid_identity_or_status", "effect", "lifecycle event ignored")
		return true
	}
	h.log.Info("codex: host tool provider lifecycle", "receipt", true, "thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID, "call_id", p.Item.ID, "method", msg.Method, "status", p.Item.Status, "host_call_known", h.calls[p.Item.ID] != nil)
	return true
}

// waitSubject is the call's operator-wait class key: "tool.action" when the
// arguments carry an action (a family action such as dag.task_hold waits on the
// operator while its siblings do not), else the tool name.
func waitSubject(call seam.ToolCall) string {
	var head struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(call.Arguments, &head)
	if head.Action == "" {
		return string(call.Name)
	}
	return string(call.Name) + "." + head.Action
}
