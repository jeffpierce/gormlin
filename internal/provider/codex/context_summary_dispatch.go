package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchContextSummary runs Gormlin's own context-summary request on a
// throwaway Codex thread. It carries no continuation, no host tools and no
// host MCP server; the thread is ephemeral so Codex does not save it. Codex's
// own tools still exist on the thread, so a tool item ends the turn with
// StopReasonToolUse instead of letting the summary turn act.
func (a *Adapter) dispatchContextSummary(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, transport Transport, managed bool) (out seam.DispatchOutcome, err error) {
	log := a.log.With(seam.LogKeyModule, string(seam.ModuleProviderCodex), seam.LogKeyOperationID, string(req.Command.OperationID), seam.LogKeyTraceID, string(req.Command.TraceID))
	logUnappliedSettings(log, req)
	started := false
	defer func() { out.Started = &started }()
	if transport == nil {
		return out, fmt.Errorf("codex: transport is nil")
	}
	defer func() {
		if e := transport.Close(); e != nil {
			log.Warn("codex: transport close failed", "cause_type", "context_summary_transport_close_failed",
				"effect", "app-server child or connection may be left running")
			if managed {
				err = e
				if started {
					out.Failure = managedUnsafeFailure()
				} else if out.Failure == nil {
					if typed, ok := managedTypedFailure(e); ok {
						out.Failure = &typed
					} else {
						out.Failure = managedFailure("cleanup_failed")
					}
				}
			}
		}
	}()
	if managed {
		if !isCapturedProtocolCredential(req.Credential) {
			return out, managedFailure("managed_credential_required")
		}
	} else {
		if isCapturedProtocolCredential(req.Credential) {
			return seam.DispatchOutcome{Failure: capturedTransportFailure()}, nil
		}
		procCred, ok := req.Credential.(seam.ProcessCredentialHandle)
		if !ok {
			return out, fmt.Errorf("codex: process credential missing")
		}
		if err = transport.Dial(ctx, procCred.Env()); err != nil {
			return a.transportFailure(nil, "dial_failed", err)
		}
	}
	session, err := a.startSummaryThread(ctx, req, transport)
	if err != nil {
		return seam.DispatchOutcome{ProviderSession: session}, err
	}
	if req.UsageObserver != nil {
		if err = req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ProviderSession: session, ObservedAt: time.Now().UTC()}); err != nil {
			return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: usage preflight: %w", err)
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			if err = marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
				return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: usage dispatch marker: %w", err)
			}
		}
	}
	started = true
	input := joinText(req.CurrentPromptInput())
	begun := time.Now()
	raw, err := transport.Do(ctx, methodTurnStart, turnStartParams{ThreadID: session.ProviderSessionID, Input: appserver.TextInput(input),
		Model: req.Binding.VendorModelID, Effort: req.ReasoningEffort, Cwd: threadWorkspace(req)})
	if err != nil {
		if failure, ok := nativeRequestPreparationFailure(err); ok {
			started = false
			out.Failure = &failure
			return out, failure
		}
		if failure, ok := turnStartRejected(err); ok {
			out.Failure = &failure
			return out, failure
		}
		return a.transportFailure(session, "turn_start_failed", err)
	}
	var result turnStartResult
	if err = decodeNotification(raw, &result); err != nil || result.TurnID == "" {
		return a.protocolFailure(session, sink, nil, req.Command.MessageID, "turn_start_result_unqualified", fmt.Errorf("turn/start did not supply a turn ID"))
	}
	session.ProviderTurnID = result.TurnID
	log.Info("codex: context summary turn started", "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID,
		"model", req.Binding.VendorModelID, "input_bytes", len(input))
	host := newHostDispatch(ctx, req, session, log)
	defer func() { host.cancel(); host.close() }()
	guard := &summaryToolGuard{inner: sink, interrupt: func() { _ = a.requestInterrupt(log, session) }, log: log, session: session}
	out, err = a.awaitTurn(ctx, log, guard, req, session, transport.Notifications(), host)
	status, cause := guard.outcomeLabel(out, err)
	if guard.toolSeen() {
		out.StopReason = seam.StopReasonToolUse
	}
	attrs := []any{"thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID, "outcome", status,
		"output_bytes", guard.outputBytes(), "duration_ms", time.Since(begun).Milliseconds()}
	if cause != "" {
		attrs = append(attrs, "cause", cause)
	}
	log.Info("codex: context summary turn ended", attrs...)
	return out, err
}

// startSummaryThread opens the ephemeral summary thread: no host MCP, no
// workspace write, no approvals.
func (a *Adapter) startSummaryThread(ctx context.Context, req seam.DispatchRequest, transport Transport) (*seam.ProviderSession, error) {
	params := map[string]any{"model": req.Binding.VendorModelID, "ephemeral": true,
		"developerInstructions": provider.HostContextInstructions(req), "approvalPolicy": "never", "sandbox": "read-only"}
	if req.WorkspaceRoot != "" {
		params["cwd"] = req.WorkspaceRoot
	}
	project, failure := projectThreadPolicyFor(req, transport, a.log)
	if failure != nil {
		return nil, failure
	}
	project.apply(params)
	raw, err := transport.Do(ctx, methodThreadStart, params)
	if err != nil {
		return nil, fmt.Errorf("codex: %s failed: %w", methodThreadStart, err)
	}
	if failure := project.qualify(ctx, methodThreadStart, raw); failure != nil {
		return nil, failure
	}
	var result threadReadResult
	if json.Unmarshal(raw, &result) != nil || result.Thread.ID == "" {
		return nil, fmt.Errorf("codex: %s returned no thread ID", methodThreadStart)
	}
	return &seam.ProviderSession{ProviderSessionID: result.Thread.ID}, nil
}

// summaryToolGuard watches the stream awaitTurn writes. The first tool event
// interrupts the turn once; output text bytes are counted for the receipt.
type summaryToolGuard struct {
	inner     seam.StreamSink
	interrupt func()
	log       *slog.Logger
	session   *seam.ProviderSession
	mu        sync.Mutex
	once      sync.Once
	tool      bool
	bytes     int
}

func (g *summaryToolGuard) Emit(ev seam.StreamEvent) error {
	if ev.Delta != nil && ev.EventType == seam.StreamContentDelta {
		g.mu.Lock()
		for _, b := range ev.Delta.Blocks {
			g.bytes += len(b.Text)
		}
		g.mu.Unlock()
	}
	switch ev.EventType {
	case seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolCompleted:
		g.once.Do(func() {
			g.mu.Lock()
			g.tool = true
			g.mu.Unlock()
			g.log.Warn("codex: context summary turn used a tool; interrupting", "thread_id", g.session.ProviderSessionID,
				"turn_id", g.session.ProviderTurnID, "effect", "turn interrupted, summary rejected")
			go g.interrupt()
		})
	}
	return g.inner.Emit(ev)
}

func (g *summaryToolGuard) toolSeen() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tool
}

func (g *summaryToolGuard) outputBytes() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.bytes
}

func (g *summaryToolGuard) outcomeLabel(out seam.DispatchOutcome, err error) (string, string) {
	cause := ""
	if err != nil {
		cause = err.Error()
	} else if out.Failure != nil {
		cause = out.Failure.UnderlyingCause.Type
	}
	switch {
	case g.toolSeen():
		return "tool_use", cause
	case err != nil || out.Failure != nil:
		return "failed", cause
	}
	if out.TerminalEventType != "" {
		return string(out.TerminalEventType), ""
	}
	return "unknown", ""
}
