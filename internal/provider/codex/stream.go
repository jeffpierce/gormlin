package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
)

func (a *Adapter) awaitTurn(ctx context.Context, log *slog.Logger, sink seam.StreamSink, req seam.DispatchRequest,
	session *seam.ProviderSession, notifCh <-chan InboundMessage, host *hostDispatch) (out seam.DispatchOutcome, err error) {
	var seq int64
	var evidence []seam.Evidence
	messageID := req.Command.MessageID
	native, errorNote := newNativeToolTracker(), turnErrorNote{}
	reports := newAssistantReportTracker()
	signals := newTurnSignals()
	signals.context.threshold = threadCompactionFor(req.ContextBudget)
	signals.quiet = newQuietWatch(time.Now())
	turn := turnEmitter{a: a, log: log, session: session, sink: sink, seq: &seq, messageID: messageID, evidence: &evidence, signals: signals,
		ctx: ctx, media: req.ModelMedia, binding: req.Binding, codexVersion: codexVersionOf(a.transport),
		conversationID: string(req.Command.ConversationID)}
	operatorCtx, cancelOperator := context.WithCancel(ctx)
	defer cancelOperator()
	defer func() {
		for _, itemID := range native.pendingIDs() {
			kind := native.pending[itemID].kind
			log.Warn("codex: native tool lifecycle incomplete",
				"thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID,
				"item_id", itemID, "kind", kind, "sequence", seq,
				"lifecycle", "pending_at_terminal", "projection", "incomplete", "effect", "tool item not shown as complete")
			evidence = append(evidence, seam.Evidence{
				Source: "codex.app-server", ProviderStatus: "native_tool_incomplete:" + kind,
				RedactionStatus: "redacted",
			})
			out.Evidence = append(out.Evidence, nativeEvidence("native_tool_incomplete:"+kind))
		}
	}()
	if err := a.emit(sink, &seq, messageID, seam.StreamMessageStarted, nil, nil, false, nil); err != nil {
		return seam.DispatchOutcome{ProviderSession: session}, fmt.Errorf("codex: emit message.started: %w", err)
	}
	if exit := turn.announceImport(ctx, req); exit != nil {
		return exit.out, exit.err
	}

	cancelCh := ctx.Done()
	var terminalWait <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	// The quiet tick lives in this select so its card emits share seq with
	// every other event of the turn: one goroutine, one writer.
	quietTicker := time.NewTicker(quietTickCadence)
	defer quietTicker.Stop()
	quietTick := quietTicker.C
	progressTicker := time.NewTicker(toolprogress.SampleInterval)
	defer progressTicker.Stop()
	progressTick := progressTicker.C
	// Codex's own retry line for this turn, read from app-server stderr. It
	// names the cause and the Retry-After wait Codex does not notify about.
	retries, cancelRetries := turn.subscribeRetries()
	defer cancelRetries()
	releaseMessage := inboundMessageReleaseScope()
	defer releaseMessage(nil)
	for {
		select {
		case request := <-host.mcpCalls:
			if err := host.requestMCP(a, request, sink, &seq, messageID); err != nil {
				return a.protocolFailure(session, sink, &seq, messageID, "host_mcp_call_failed", err)
			}
		case done := <-host.done:
			if err := host.complete(a, done, sink, &seq, messageID); err != nil {
				return a.protocolFailure(session, sink, &seq, messageID, "host_tool_completion_failed", err)
			}
			// Time spent running a host tool is not the model being quiet.
			if err := signals.quiet.progressed(turn, time.Now()); err != nil {
				exit := turn.exit(fmt.Errorf("codex: emit quiet status: %w", err))
				return exit.out, exit.err
			}
		case <-progressTick:
			if err := host.emitProgress(a, sink, &seq, messageID); err != nil {
				exit := turn.exit(err)
				return exit.out, exit.err
			}
		case now := <-quietTick:
			toolBusy := len(native.pending) > 0 || host.inFlight > 0
			if err := signals.quiet.tick(turn, now, toolBusy); err != nil {
				exit := turn.exit(fmt.Errorf("codex: emit quiet status: %w", err))
				return exit.out, exit.err
			}
		case observed, open := <-retries:
			if !open {
				retries = nil // A closed channel would fire forever.
				continue
			}
			if err := signals.quiet.noteRetry(turn, retryCauseOf(observed)); err != nil {
				exit := turn.exit(fmt.Errorf("codex: emit retry cause: %w", err))
				return exit.out, exit.err
			}
		case <-terminalWait:
			log.Warn("codex: interrupt terminal wait expired", "receipt", true, "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID, "terminal_proven", false, "result", "terminal_wait_expired", "effect", "turn ends as an error; Codex may still be running it")
			return seam.DispatchOutcome{ProviderSession: session, Usage: signals.usage, Evidence: evidence}, fmt.Errorf("codex: interrupt terminal was not observed")
		case <-cancelCh:
			cancelCh = nil
			// The operator stopped the turn: stop counting quiet time while the
			// interrupt settles; turn/completed closes the card via settle.
			quietTick = nil
			progressTicker.Stop()
			progressTick = nil
			host.closeProgress()
			retries = nil
			interruptErr := host.interruptTurn(a)
			if interruptErr != nil {
				evidence = append(evidence, seam.Evidence{
					Source: "codex.app-server", ProviderStatus: "turn_interrupt_failed", RedactionStatus: "redacted",
				})
			}
			timer = time.NewTimer(interruptTimeout)
			terminalWait = timer.C

		case msg, open := <-notifCh:
			if !open {
				return a.protocolFailure(session, sink, &seq, messageID, "notification_channel_closed",
					fmt.Errorf("app-server notification channel closed before turn/completed"))
			}
			releaseMessage(&msg)

			if (msg.Request || msg.ID != nil) && msg.Method == "item/tool/call" {
				if err := host.request(a, msg, sink, &seq, messageID); err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "host_tool_request_rejected", err)
				}
				continue
			}
			if msg.Request || msg.ID != nil {
				evidence = a.routeServerRequest(operatorCtx, log, req, evidence, msg)
				continue
			}

			if threadWarning(msg, session) {
				if err := turn.observeWarning(msg.Method, msg.Params); err != nil {
					exit := turn.exit(fmt.Errorf("codex: emit warning: %w", err))
					return exit.out, exit.err
				}
				continue
			}
			if msg.Decision == managedbroker.ReleasedHostMCPIntent {
				matched, _ := host.observeOwnMCP(msg)
				host.dispatchMatchedMCP(a, matched, sink, &seq, messageID)
				continue
			}
			if !belongsToTurn(msg, session) {
				if isNativeObservation(msg.Method) {
					kind, itemID := nativeNotificationIdentity(msg)
					log.Warn("codex: native observation coordinates did not match active turn",
						"method", msg.Method, "observed_thread_id", nativeThreadID(msg),
						"observed_turn_id", nativeTurnID(msg), "item_id", itemID, "kind", kind,
						"lifecycle", "mismatched_coordinates", "projection", "rejected", "effect", "observation ignored")
					evidence = append(evidence, seam.Evidence{
						Source: "codex.app-server", ProviderStatus: "native_tool_mismatched_coordinates",
						RedactionStatus: "redacted",
					})
				} else {
					log.Debug("codex: ignored notification outside active turn", "method", msg.Method)
				}
				continue
			}
			if matched, owned := host.observeOwnMCP(msg); owned {
				host.dispatchMatchedMCP(a, matched, sink, &seq, messageID)
				continue
			}
			if host.observe(msg) {
				continue
			}
			if err := turn.progressed(msg.Method); err != nil {
				exit := turn.exit(fmt.Errorf("codex: emit progress status: %w", err))
				return exit.out, exit.err
			}
			switch msg.Method {
			case notifyAgentMessageDelta:
				var p agentMessageDeltaParams
				if err := decodeNotification(msg.Params, &p); err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "agent_message_delta_unqualified", err)
				}
				delta := seam.TextContent(p.Delta)
				reports.observeDelta(p.ItemID, p.Delta)
				if len(delta.Blocks) > 0 {
					delta.Blocks[0].ProviderItemID = p.ItemID
				}
				itemID := p.ItemID
				if err := a.emit(sink, &seq, messageID, seam.StreamContentDelta, &delta, &itemID, false, nil); err != nil {
					exit := turn.exit(fmt.Errorf("codex: emit content.delta: %w", err))
					return exit.out, exit.err
				}
			case notifyItemStarted:
				if exit := turn.startNativeItem(&native, msg); exit != nil {
					return exit.out, exit.err
				}
			case notifyItemCompleted:
				if exit := turn.completeNativeItem(&native, &reports, msg); exit != nil {
					return exit.out, exit.err
				}
			case notifyMCPToolProgress, notifyCommandOutputDelta:
				if exit := turn.progressNativeItem(&native, msg); exit != nil {
					return exit.out, exit.err
				}
			case notifyTokenUsage:
				var p tokenUsageParams
				if err := decodeNotification(msg.Params, &p); err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "token_usage_unqualified", err)
				}
				facts, err := usageFromTokenInfo(p.Info)
				if err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "token_usage_last_missing", err)
				}
				raw, err := json.Marshal(facts)
				if err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "token_usage_marshal_failed", err)
				}
				signals.usage = &seam.Usage{Source: "codex.app-server.turn/tokenUsage", Confidence: "partial_last_snapshot", Facts: raw}
				turn.observeRequestContext(p.Info)
				if req.UsageObserver != nil {
					sourceMethod := msg.Method
					if p.ObservedMethod != "" {
						sourceMethod = p.ObservedMethod
					}
					if err := req.UsageObserver.Observe(context.WithoutCancel(ctx), usageObservation(p.Info, session, sourceMethod, "usage_update", time.Now())); err != nil {
						return seam.DispatchOutcome{ProviderSession: session, Usage: signals.usage, Evidence: evidence}, fmt.Errorf("codex: observe usage: %w", err)
					}
				}

			case notifyTurnCompleted:
				var p struct {
					Turn struct {
						Status string          `json:"status"`
						Error  json.RawMessage `json:"error"`
					} `json:"turn"`
				}
				if err := json.Unmarshal(msg.Params, &p); err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "terminal_unqualified", err)
				}
				status, overflowed, err := decodeTurnCompleted(msg.Params, errorNote)
				if err != nil {
					return a.protocolFailure(session, sink, &seq, messageID, "terminal_unqualified", err)
				}
				if err := turn.settle(status); err != nil {
					exit := turn.exit(fmt.Errorf("codex: settle live status: %w", err))
					return exit.out, exit.err
				}
				finished, finishErr := a.finishNativeTurn(log, session, sink, &seq, messageID, status, turn.failure(status, p.Turn.Error), host, reports, signals.usage, evidence)
				return nativeTurnOverflow(log, req, finished, finishErr, overflowed)
			case notifyTurnStarted:
				// message.started was already framed before the loop.
				log.Debug("codex: redundant turn/started notification observed")
			default:
				// The error-notification note feeds overflow recovery; the turn
				// emitter shows retries, warnings and reroutes. Both may read one.
				noted := errorNote.observe(log, msg.Method, msg.Params)
				if handled, err := turn.observeExtra(msg); err != nil {
					exit := turn.exit(fmt.Errorf("codex: emit %s observation: %w", msg.Method, err))
					return exit.out, exit.err
				} else if !handled && !noted {
					log.Debug("codex: ignoring unrecognized notification", "method", msg.Method)
				}
			}
		}
	}
}
