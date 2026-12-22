package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptTimeout bounds turn/interrupt when Dispatch's own ctx has already
// been cancelled. It must never be issued on the cancelled context itself
// (doc.go's contract, ports.go:29-35): a request written against an already
// -done context either never leaves this process or races its own
// cancellation, and either way the app-server never learns to stop the
// child-process turn it is still running. A fresh, short-lived context is
// what actually gets the interrupt onto the wire.
const interruptTimeout = 10 * time.Second

// Transport is the seam over the codex app-server child process. It is
// deliberately the smallest shape this adapter needs — Dial, Do,
// Notifications, Close — and is satisfied by the transport sibling
// (internal/provider/codex's appserver leaf, built as its own task) at the
// integration join; this file never imports that leaf directly, so the two
// build and test independently.
type Transport interface {
	// Dial starts (or verifies an already-started) app-server child with
	// env appended to its process environment, and completes the
	// initialize/initialized handshake before returning. JOIN CORRECTION
	// (code wins): this interface originally required Dial to skip
	// the handshake and expected the server to SEND an "initialized"
	// notification afterward. The landed transport proves both wrong —
	// appserver.Dial performs initialize and then sends the initialized
	// notification itself (appserver/conn.go handshake), and "initialized"
	// is a client-to-server notification (appserver/wire.go
	// MethodInitialized), so no inbound one ever arrives. Dispatch below no
	// longer performs that ceremony.
	Dial(ctx context.Context, env []string) error

	// Do sends one JSON-RPC request (method, params) and returns its
	// result payload, blocking until the matching response arrives or ctx
	// is done. params marshals to JSON; a nil-shaped params value is valid
	// for methods that take no arguments.
	Do(ctx context.Context, method string, params any) (json.RawMessage, error)

	// Notifications returns the channel every inbound server-to-client
	// message arrives on, in wire order, for the life of the dial: both
	// notifications (ID nil) and server-originated requests (ID set) that
	// this adapter qualifies. Only host tool requests carry a deferred Reply.
	// A closed channel means
	// the transport gave up on the child.
	Notifications() <-chan InboundMessage

	// Close releases the child process and its I/O. Idempotent.
	Close() error
}

// InboundMessage is one server-to-client wire message. A notification has a
// nil ID; a server request (e.g. an approval or auth prompt) carries the ID
// it expects a reply keyed to. Reply is supplied only by the owned transport
// for dynamic host tools; approval and auth prompts remain fail-closed.
type InboundMessage struct {
	Method         string
	Params         json.RawMessage
	ID             json.RawMessage
	Request        bool
	Answered       bool
	Decision       string
	Reply          func(any, error)
	ReleasePayload func()
}

func (m *InboundMessage) releasePayload() {
	if m != nil && m.ReleasePayload != nil {
		m.ReleasePayload()
		m.ReleasePayload = nil
	}
}

// Adapter is seam.ProviderAdapter for PMB-Q06-FASTFOLLOW-OPENAI-001 over
// RT-OPENAI-SUBSCRIPTION-APPSERVER (doc.go).
type Adapter struct {
	bindingID           seam.OpaqueID
	transport           Transport
	log                 *slog.Logger
	nativeTurnQualified func(context.Context, seam.ProviderSession) error
	hostResources       hostMCPResources
}

// New constructs the Codex app-server adapter for bindingID over transport.
// A nil log defaults to slog.Default(), matching the rest of this codebase's
// leaves (e.g. internal/message.New, authority.go:150-153).
func New(bindingID seam.OpaqueID, transport Transport, log *slog.Logger) *Adapter {
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{bindingID: bindingID, transport: transport, log: log}
}

// BindingID implements seam.ProviderAdapter.
func (a *Adapter) BindingID() seam.OpaqueID { return a.bindingID }

// SupportsImageInput is true because request history and native tool replies
// are hydrated by the message authority and encoded as app-server image items.
func (*Adapter) SupportsImageInput() bool { return true }

func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if a == nil || a.transport == nil {
		return seam.DispatchOutcome{}, fmt.Errorf("codex: transport is nil")
	}
	if req.Purpose == seam.PurposeContextCompaction {
		return a.dispatchContextSummary(ctx, req, sink, a.transport, false)
	}
	return a.dispatch(ctx, req, sink, a.transport, false)
}

func (a *Adapter) dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, transport Transport, managed bool) (out seam.DispatchOutcome, err error) {
	log := a.log.With(seam.LogKeyModule, string(seam.ModuleProviderCodex), seam.LogKeyOperationID, string(req.Command.OperationID), seam.LogKeyTraceID, string(req.Command.TraceID))
	logUnappliedSettings(log, req)
	started := false
	defer func() {
		out.Started = &started
		if req.Continuation != nil {
			out.Continuation = &req.Continuation.Decision
			if started && !observedNativeTerminal(out) && out.Failure == nil {
				decision, failure := req.Continuation.Authorize(context.Background(), seam.RemoteContinuation{Failure: "native_turn_terminal_unconfirmed"})
				if failure == nil {
					req.Continuation.Decision = decision
				}
				out.Failure = failure
			}
		}
	}()
	if transport == nil {
		return out, fmt.Errorf("codex: transport is nil")
	}
	defer func() {
		if e := transport.Close(); e != nil {
			causeType := "transport_close_failed"
			if managed {
				causeType = "managed_cleanup_or_output_unconfirmed"
			}
			log.Warn("codex: transport close failed", "cause_type", causeType, "effect", "app-server child or connection may be left running")
			// Cleanup already has its own bounded diagnostic. It supplies the
			// dispatch failure only when the operation didn't fail first.
			if managed && err == nil && out.Failure == nil {
				err = e
				if started {
					out.Failure = managedUnsafeFailure()
				} else {
					if typed, ok := managedTypedFailure(e); ok {
						out.Failure = &typed
					} else {
						out.Failure = managedFailure("cleanup_failed")
					}
				}
			}
		}
	}()
	if req.Continuation == nil {
		return out, fmt.Errorf("codex: continuation authority missing")
	}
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
		log.Info("codex: dial starting", "continuation_mode", req.Continuation.Decision.Mode)
		if err = transport.Dial(ctx, procCred.Env()); err != nil {
			return a.transportFailure(nil, "dial_failed", err)
		}
	}
	host := newHostDispatch(ctx, req, nil, log)
	hostToolCount := 0
	if req.HostTools != nil {
		hostToolCount = len(req.HostTools.Definitions)
	}
	log.Info("codex: accepted host tool snapshot received", "control_present", req.HostTools != nil,
		"definition_count", hostToolCount)
	mcpLog := log
	if revision := req.Command.ConfigRevision.String(); revision != "" {
		mcpLog = log.With("config_revision", revision)
	}
	hostMCP := &hostMCPOperation{control: req.HostTools, host: host, log: mcpLog, resources: a.hostResources,
		compaction: threadCompactionFor(req.ContextBudget)}
	defer func() {
		host.cancel()
		hostMCP.release()
		host.close()
	}()
	session, refusal, failure, err := a.prepareSessionNoted(ctx, req, hostMCP)
	if err != nil || failure != nil {
		return seam.DispatchOutcome{ProviderSession: session, Failure: failure}, err
	}
	host.session = session
	decision := req.Continuation.Decision
	input, report, err := buildBoundedContextInputs(ctx, req, codexFrameBytes)
	if err != nil && ctx.Err() != nil {
		log.Info("codex: request preparation stopped", "cause", ctx.Err().Error())
		return seam.DispatchOutcome{ProviderSession: session}, ctx.Err()
	}
	if err != nil {
		log.Warn("codex: request context could not be prepared", "continuation_mode", decision.Mode,
			"continuation_reason", decision.Reason, "request_bytes", report.RequestBytes, "cause", err.Error(), "effect", "turn failed before dispatch")
		return a.protocolFailure(nil, sink, nil, req.Command.MessageID, "context_unrepresentable", err)
	}
	announcement := importAnnouncement{mode: decision.Mode, reason: decision.Reason, report: report,
		conversationID: string(req.Command.ConversationID), threadID: session.ProviderSessionID, codexError: refusal,
		summaryBytes: len(req.ContextSummary)}
	logContextImport(log, announcement)
	ctx = withImportAnnouncement(ctx, announcement)
	if err = req.Continuation.BeforeTurn(ctx, req.Continuation.Decision, *session); err != nil {
		return seam.DispatchOutcome{ProviderSession: session}, err
	}
	if req.UsageObserver != nil {
		at := time.Now().UTC()
		effectiveContinuation := req.Continuation.Decision
		if err = req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{
			ProviderSession:    session,
			NativeContinuation: &effectiveContinuation,
			ObservedAt:         at,
		}); err != nil {
			return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: usage preflight: %w", err)
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			if err = marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
				return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: usage dispatch marker: %w", err)
			}
		}
	}
	// A durable pending attempt now exists. Even a lost turn/start response
	// may conceal a paid turn, so the attempt cannot be silently retried.
	started = true
	raw, err := transport.Do(ctx, methodTurnStart, turnStartParams{ThreadID: session.ProviderSessionID, Input: input, Model: req.Binding.VendorModelID, Effort: req.ReasoningEffort, Cwd: threadWorkspace(req)})
	if err != nil {
		if failure, ok := nativeRequestPreparationFailure(err); ok {
			started = false
			out.Failure = &failure
			return out, failure
		}
		// A provider-phase refusal keeps started=true: a non-definitive RPC
		// error may still hide a paid turn, and the message says so.
		if failure, ok := turnStartRejected(err); ok {
			if !managed {
				log.Info("codex: turn/start rejected", "receipt", true, "reason", failure.UnderlyingCause.Reason,
					"provider_status", failure.UnderlyingCause.ProviderStatus, "no_effect", failure.Phase == seam.PhaseValidation)
			}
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
	// The app-server has acknowledged this exact turn. Qualify inbox
	// delivery now, not while the turn/start request is still unsent.
	seam.ObserveProviderHandoff(ctx, req.UsageObserver)
	observeCtx, cancel := context.WithTimeout(context.Background(), interruptTimeout)
	err = req.Continuation.ObserveTurn(observeCtx, *session)
	if err == nil {
		if observer, ok := req.UsageObserver.(seam.NativeUsageTurnObserver); ok {
			err = observer.ObserveNativeTurn(observeCtx, *session)
		}
	}
	if err == nil && a.nativeTurnQualified != nil {
		err = a.nativeTurnQualified(observeCtx, *session)
	}
	cancel()
	if err != nil {
		interruptCtx, cancel := context.WithTimeout(context.Background(), interruptTimeout)
		_, _ = transport.Do(interruptCtx, methodTurnInterrupt, turnInterruptParams{ThreadID: session.ProviderSessionID, TurnID: session.ProviderTurnID})
		cancel()
		return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: persist turn identity: %w", err)
	}
	log.Info("codex: turn started", "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID)
	return a.awaitTurn(ctx, log, sink, req, session, transport.Notifications(), host)
}
